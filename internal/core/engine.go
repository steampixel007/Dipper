package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type permanentConflict interface {
	Permanent() bool
	ConflictPath() string
}

type unownedFileConflict interface {
	permanentConflict
	Unowned() bool
}

type conflictNotice struct {
	message string
	cause   error
}

func (e conflictNotice) Error() string { return e.message }
func (e conflictNotice) Unwrap() error { return e.cause }

func FileConflictMessage(path string, unowned bool) string {
	message := "目标文件已被其他下载任务占用，已跳过重复资源"
	if unowned {
		message = "发现已有文件，请处理冲突后重新下载"
	}
	if path != "" {
		message += "：" + path
	}
	return message
}

// UnownedConflictPath also reads conflicts saved before the path was stored separately.
func (r TaskRecord) UnownedConflictPath() string {
	if !r.NeedsManualRetry() {
		return ""
	}
	if r.UnownedFile {
		if r.ConflictPath != "" {
			return r.ConflictPath
		}
		if path, ok := strings.CutPrefix(r.LastError, "发现已有文件，请先移走或改名后重新下载："); ok {
			return path
		}
	}
	if path, ok := strings.CutPrefix(r.LastError, "目标文件已存在且未被 Dipper 认领："); ok {
		return path
	}
	return ""
}

func checkFailure(err error) error {
	if _, ok := err.(conflictNotice); ok {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var failures []error
		for _, cause := range joined.Unwrap() {
			failures = append(failures, checkFailure(cause))
		}
		return errors.Join(failures...)
	}
	return err
}

func (c *Core) PreviewDirectory(anime Anime) (string, error) {
	if strings.TrimSpace(anime.ID) == "" {
		return "", errors.New("anime ID is required")
	}
	var dir string
	err := c.readTx(context.Background(), func(_ *sql.Tx, s *diskState) error {
		dir = animeDirectory(s, anime)
		return nil
	})
	return dir, err
}

func resourceKey(r Resource) string {
	if r.ID != "" {
		return r.ID
	}
	if hash, err := ResourceHash(r); err == nil {
		return hash
	}
	return r.TorrentURL
}

func (c *Core) CreateSubscription(ctx context.Context, anime Anime, group Group, rule Rule, history []Resource, selectedIDs []string) (Subscription, error) {
	var result Subscription
	if strings.TrimSpace(anime.ID) == "" || strings.TrimSpace(group.ID) == "" {
		return result, errors.New("anime and group IDs are required")
	}
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return result, err
	}
	defer done()
	selected := map[string]bool{}
	for _, id := range selectedIDs {
		selected[id] = true
	}
	known := map[string]bool{}
	matches := make([]MatchResult, len(history))
	for i, r := range history {
		key := resourceKey(r)
		if key == "" {
			return result, errors.New("history resource has no identity")
		}
		if known[key] {
			return result, fmt.Errorf("duplicate history resource: %s", key)
		}
		known[key] = true
		matches[i] = Match(r.Title, rule)
		if selected[key] && !matches[i].Matches {
			return result, fmt.Errorf("selected resource does not match rule: %s", key)
		}
	}
	for id := range selected {
		if !known[id] {
			return result, fmt.Errorf("selected resource missing from history: %s", id)
		}
	}
	id := SubscriptionID(anime.ID, group.ID)
	var creationCtx context.Context
	var creationDone func()
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return result, err
	}
	err = c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		if _, ok := s.Subscriptions[id]; ok {
			return ErrExists
		}
		result = Subscription{ID: id, Anime: anime, Group: group, Rule: NormalizeRule(rule), Directory: animeDirectory(s, anime), Revision: 1, CreatedAt: c.opts.Now(), NextCheck: c.opts.Now().Add(c.opts.Interval), Items: map[string]Item{}}
		for i, r := range history {
			key := resourceKey(r)
			m := matches[i]
			item := Item{Resource: r, Read: true, Status: ItemExcluded, Reason: m.Reason}
			item.Hash, _ = ResourceHash(r)
			if m.Matches {
				item.Status = ItemSkipped
				item.Reason = "创建订阅时取消勾选"
				if selected[key] {
					item.Status = ItemPending
					item.Read = false
					item.Reason = "等待提交下载"
					item.Explicit = true
				}
			}
			if item.Status == ItemPending {
				if err := c.enqueue(ctx, tx, s, &result, &item); err != nil {
					return err
				}
			}
			result.Items[key] = item
		}
		s.Subscriptions[id] = result
		creationCtx, creationDone = c.registerLocked(ctx, id)
		return nil
	})
	release()
	if creationDone != nil {
		defer creationDone()
	}
	if err != nil {
		return Subscription{}, err
	}
	err = c.flush(creationCtx, id, false, true)
	failure := checkFailure(err)
	var readErr error
	if failure != nil && ctx.Err() == nil {
		readErr = c.transaction(ctx, func(_ *sql.Tx, s *diskState) error {
			if err := creationCtx.Err(); err != nil {
				return err
			}
			current, ok := s.Subscriptions[id]
			if !ok {
				return ErrNotFound
			}
			if current.Revision != result.Revision {
				return ErrStale
			}
			result = current
			result.LastError = failure.Error()
			result.Failures++
			result.NextCheck = c.opts.Now().Add(c.backoff(result.Failures))
			s.Subscriptions[id] = result
			return nil
		})
	} else {
		readErr = c.readTx(ctx, func(_ *sql.Tx, s *diskState) error {
			if err := creationCtx.Err(); err != nil {
				return err
			}
			current, ok := s.Subscriptions[id]
			if !ok {
				return ErrNotFound
			}
			if current.Revision != result.Revision {
				return ErrStale
			}
			result = current
			return nil
		})
	}
	if err == nil {
		err = readErr
	}
	c.signal()
	return result, err
}

func (c *Core) enqueue(ctx context.Context, tx *sql.Tx, s *diskState, sub *Subscription, item *Item) error {
	if item.Hash == "" {
		return nil
	}
	record, err := taskByHash(ctx, tx, item.Hash)
	if err == nil {
		if record.NeedsManualRetry() {
			item.Status, item.Read = ItemSkipped, true
			item.Reason, item.LastError = record.LastError, record.LastError
			item.NextRetry = time.Time{}
		} else if record.Accepted {
			item.Read = true
			item.Status = ItemDownloaded
			item.Reason = "该 BT 资源已提交"
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	resource := item.Resource
	if hash, hashErr := ResourceHash(resource); hashErr != nil || hash != item.Hash {
		resource.Magnet = "magnet:?xt=urn:btih:" + item.Hash
	}
	directory, err := groupDirectory(ctx, tx, s, sub)
	if err != nil {
		return err
	}
	return saveTask(ctx, tx, TaskRecord{Task: DownloadTask{Hash: item.Hash, AnimeID: sub.Anime.ID, SubscriptionID: sub.ID, Resource: resource, Directory: directory, SharedDirectory: true}})
}

func (c *Core) UpdateRule(ctx context.Context, id string, rule Rule) error {
	err := c.transaction(ctx, func(_ *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		sub.Rule = NormalizeRule(rule)
		sub.Revision++
		c.cancelSubscriptionLocked(id)
		s.Subscriptions[id] = sub
		return nil
	})
	if err == nil {
		c.signal()
	}
	return err
}

// acquireDelivery takes the delivery slot described on Core.delivery; the
// returned function releases it.
func (c *Core) acquireDelivery(ctx context.Context) (release func(), err error) {
	select {
	case c.delivery <- struct{}{}:
		return func() { <-c.delivery }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// supersedeBlockedTask clears a removal a failed or interrupted delete left
// behind, so an explicit new intent is not swept up when recovery finishes it.
// The caller holds the delivery slot, so the tombstone cannot belong to a
// removal still in flight.
func (c *Core) supersedeBlockedTask(ctx context.Context, tx *sql.Tx, hash string) error {
	if hash == "" {
		return nil
	}
	record, err := taskByHash(ctx, tx, hash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if !record.Removing && !record.NeedsManualRetry() {
		return nil
	}
	record.Accepted, record.Independent = false, false
	record.Removing, record.RemoveRedownload = false, false
	record.Attempts, record.LastError, record.NextRetry = 0, "", time.Time{}
	record.UnownedFile, record.ConflictPath, record.ConflictFolder = false, "", ""
	return saveTask(ctx, tx, record)
}

// DownloadExisting records explicit download intents and returns whether they
// were saved, even when a later delivery attempt fails.
func (c *Core) DownloadExisting(ctx context.Context, id string, history []Resource, selectedIDs []string) (bool, error) {
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	resources := map[string]Resource{}
	for _, r := range history {
		key := resourceKey(r)
		if key == "" {
			return false, errors.New("history resource has no identity")
		}
		if _, exists := resources[key]; exists {
			return false, fmt.Errorf("duplicate history resource: %s", key)
		}
		resources[key] = r
	}
	for _, key := range selectedIDs {
		if _, ok := resources[key]; !ok {
			return false, fmt.Errorf("selected resource missing from history: %s", key)
		}
	}
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return false, err
	}
	err = c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		for _, key := range selectedIDs {
			r := resources[key]
			hash, _ := ResourceHash(r)
			if old, ok := sub.Items[key]; ok && old.Hash != "" {
				if hash != "" && old.Hash != hash {
					return fmt.Errorf("resource identity changed: %s", key)
				}
				if hash == "" {
					hash = old.Hash
					r.Magnet = "magnet:?xt=urn:btih:" + hash
				}
			}
			if err := c.supersedeBlockedTask(ctx, tx, hash); err != nil {
				return err
			}
			item := Item{Resource: r, Hash: hash, Status: ItemPending, Reason: "主动补下载，等待提交", Explicit: true}
			if err := c.enqueue(ctx, tx, s, &sub, &item); err != nil {
				return err
			}
			sub.Items[key] = item
		}
		s.Subscriptions[id] = sub
		return nil
	})
	release()
	if err != nil {
		return false, err
	}
	err = c.flush(ctx, id, false, true)
	c.signal()
	return true, err
}

func (c *Core) SetPaused(ctx context.Context, id string, paused bool) error {
	err := c.transaction(ctx, func(_ *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		if sub.Paused != paused {
			c.cancelSubscriptionLocked(id)
			sub.Paused = paused
			sub.Revision++
			if !paused {
				sub.NextCheck = c.opts.Now()
			}
			s.Subscriptions[id] = sub
		}
		return nil
	})
	if err == nil {
		c.signal()
	}
	return err
}

// RemoveSubscription stops tracking an anime and group. Submissions the
// downloader has not accepted yet are dropped so they never start; accepted
// transfers keep running and their records stay, because Start replays them
// to restore the running engine. Files on disk are never touched.
func (c *Core) RemoveSubscription(ctx context.Context, id string) error {
	_, err := c.RemoveSubscriptionWithUndo(ctx, id)
	return err
}

type RemovedSubscription struct {
	Subscription Subscription
	Tasks        []TaskRecord
}

func (c *Core) RemoveSubscriptionWithUndo(ctx context.Context, id string) (RemovedSubscription, error) {
	var removed RemovedSubscription
	err := c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		removed.Subscription = sub
		c.cancelSubscriptionLocked(id)
		delete(s.Subscriptions, id)
		tasks, err := readTasks(ctx, tx)
		if err != nil {
			return err
		}
		for _, r := range tasks {
			if r.Accepted || r.Independent || r.Task.SubscriptionID != id {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM core_tasks WHERE hash=?`, r.Task.Hash); err != nil {
				return err
			}
			removed.Tasks = append(removed.Tasks, r)
		}
		return nil
	})
	if err == nil {
		c.signal()
	}
	return removed, err
}

func (c *Core) RestoreSubscription(ctx context.Context, removed RemovedSubscription) error {
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return err
	}
	defer release()
	err = c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		sub := removed.Subscription
		if sub.ID == "" {
			return ErrNotFound
		}
		if _, exists := s.Subscriptions[sub.ID]; exists {
			return ErrExists
		}
		for _, record := range removed.Tasks {
			if _, err := taskByHash(ctx, tx, record.Task.Hash); err == nil {
				return ErrStale
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err := saveTask(ctx, tx, record); err != nil {
				return err
			}
		}
		sub.Revision++
		s.Subscriptions[sub.ID] = sub
		return nil
	})
	if err == nil {
		c.signal()
	}
	return err
}

// DeleteTask forgets a delivery and marks its pending or downloaded items
// skipped. The caller owns removing the transfer and its files.
func (c *Core) DeleteTask(ctx context.Context, hash string) error {
	return c.RemoveTask(ctx, hash, false, nil)
}

// ResetTask queues a fresh delivery. Without a surviving subscription item,
// the saved task becomes an independent intent using its original source and folder.
func (c *Core) ResetTask(ctx context.Context, hash string) error {
	return c.RemoveTask(ctx, hash, true, nil)
}

// RemoveTask cancels admissions for hash and waits for delivery to finish before
// invoking remove outside the state lock. A true result means the downloader
// forgot the task, even if deleting its files returned a cleanup error; core must
// then finalize the intent so restart cannot resurrect it. A false result keeps
// the saved intent. A nil callback only updates core's delivery state.
func (c *Core) RemoveTask(ctx context.Context, hash string, redownload bool, remove func() (removed bool, err error)) error {
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return err
	}
	defer done()
	c.mu.Lock()
	c.removing[hash]++
	for op := range c.active {
		if op.hash == hash {
			op.cancel()
		}
	}
	c.mu.Unlock()
	var release func()
	defer func() {
		// Clear removing before releasing delivery so the next holder of the
		// slot never sees a stale removing count from this completed removal.
		c.mu.Lock()
		c.removing[hash]--
		if c.removing[hash] == 0 {
			delete(c.removing, hash)
		}
		c.mu.Unlock()
		if release != nil {
			release()
		}
	}()
	release, err = c.acquireDelivery(ctx)
	if err != nil {
		return err
	}
	if err := c.writeTx(ctx, func(tx *sql.Tx) error {
		record, err := taskByHash(ctx, tx, hash)
		if err == nil {
			// The tombstone is the durable intent: a crash after this commit
			// leaves a state startup recovery completes.
			record.Removing, record.RemoveRedownload = true, redownload
			return saveTask(ctx, tx, record)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		s, err := loadState(ctx, tx)
		if err != nil {
			return err
		}
		for _, sub := range s.Subscriptions {
			for _, item := range sub.Items {
				if item.Hash == hash && (item.Status == ItemDownloaded || item.Status == ItemPending) {
					return errNoChange
				}
			}
		}
		return ErrTaskNotFound
	}); err != nil {
		return err
	}
	var removeErr error
	if remove != nil {
		removed, err := remove()
		if !removed {
			if err == nil {
				err = errors.New("downloader did not remove the task")
			}
			return err
		}
		removeErr = err
		// Once the downloader forgot it, caller cancellation cannot leave a
		// saved accepted record that a later startup would replay.
		ctx = context.WithoutCancel(ctx)
	}
	status, reason, read := ItemSkipped, "已删除下载任务", true
	if redownload {
		status, reason, read = ItemPending, "等待重新下载", false
	}
	return errors.Join(removeErr, c.forgetTask(ctx, hash, status, reason, read))
}

func (c *Core) forgetTask(ctx context.Context, hash string, status ItemStatus, reason string, read bool) error {
	err := c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		found := false
		record, recordErr := taskByHash(ctx, tx, hash)
		if recordErr == nil {
			found = true
			if _, err := tx.ExecContext(ctx, `DELETE FROM core_tasks WHERE hash=?`, hash); err != nil {
				return err
			}
		} else if !errors.Is(recordErr, sql.ErrNoRows) {
			return recordErr
		}
		hasItem := false
		for id, sub := range s.Subscriptions {
			changed := false
			for key, item := range sub.Items {
				conflictSkipped := recordErr == nil && item.Status == ItemSkipped &&
					item.LastError != "" && item.LastError == record.LastError
				if item.Hash != hash || (item.Status != ItemDownloaded && item.Status != ItemPending && !conflictSkipped) {
					continue
				}
				hasItem = true
				found = true
				if status == ItemPending && item.Status == ItemPending {
					continue
				}
				item.Status = status
				item.Read = read
				item.Reason = reason
				item.LastError = ""
				item.NextRetry = time.Time{}
				if conflictSkipped && status == ItemPending {
					item.Explicit = true
				}
				sub.Items[key] = item
				changed = true
			}
			if changed {
				s.Subscriptions[id] = sub
			}
		}
		if !found {
			return ErrTaskNotFound
		}
		if status == ItemPending && !hasItem && recordErr == nil {
			record.Accepted = false
			record.Independent = true
			record.Removing = false
			record.RemoveRedownload = false
			record.Attempts = 0
			record.LastError = ""
			record.NextRetry = time.Time{}
			record.UnownedFile, record.ConflictPath, record.ConflictFolder = false, "", ""
			return saveTask(ctx, tx, record)
		}
		return nil
	})
	if err == nil {
		c.signal()
	}
	return err
}

// recoverRemovals finishes removals whose two halves a crash or a downloader
// failure separated: the tombstone (TaskRecord.Removing) was committed before
// the downloader was told to forget the task, and core's records were not
// finalized yet. Recovery removes what the downloader still holds and then
// finalizes, so the stores converge no matter where the process died. A
// downloader failure backs off through the record's NextRetry.
func (c *Core) recoverRemovals(ctx context.Context, force bool) {
	tasks, err := c.ListTasks()
	if err != nil {
		return
	}
	c.recoverTasks(ctx, tasks, force)
}

func (c *Core) recoverTasks(ctx context.Context, tasks []TaskRecord, force bool) {
	for _, record := range tasks {
		if !record.Removing {
			continue
		}
		if err := ctx.Err(); err != nil {
			return
		}
		release, err := c.acquireDelivery(ctx)
		if err != nil {
			return
		}
		c.recoverRemoval(ctx, record.Task.Hash, force)
		release()
	}
}

// recoverRemoval finishes one tombstone while holding the delivery slot, so a
// re-download recorded in the meantime supersedes it instead of racing the
// finalize. The record is re-read under the slot for the same reason.
func (c *Core) recoverRemoval(ctx context.Context, hash string, force bool) {
	var record TaskRecord
	err := c.readTablesTx(ctx, func(tx *sql.Tx) error {
		latest, err := taskByHash(ctx, tx, hash)
		record = latest
		return err
	})
	if err != nil || !record.Removing {
		return
	}
	if !force && !record.NextRetry.IsZero() && record.NextRetry.After(c.opts.Now()) {
		return
	}
	c.mu.Lock()
	busy := c.removing[hash] > 0
	c.mu.Unlock()
	if busy {
		return
	}
	if c.opts.Downloader != nil {
		if removeErr := c.opts.Downloader.Remove(hash); removeErr != nil {
			_ = c.writeTx(ctx, func(tx *sql.Tx) error {
				latest, err := taskByHash(ctx, tx, hash)
				if err != nil {
					return err
				}
				latest.LastError = removeErr.Error()
				latest.Attempts++
				latest.NextRetry = c.opts.Now().Add(c.backoff(latest.Attempts))
				return saveTask(ctx, tx, latest)
			})
			return
		}
	}
	status, reason, read := ItemSkipped, "已删除下载任务", true
	if record.RemoveRedownload {
		status, reason, read = ItemPending, "等待重新下载", false
	}
	_ = c.forgetTask(ctx, hash, status, reason, read)
}

type feedCheck struct {
	sub      Subscription
	state    *diskState
	revision uint64
}

func (c *Core) beginCheck(ctx context.Context, id string) (feedCheck, context.Context, func(), error) {
	var check feedCheck
	var cleanup func()
	err := c.readTx(ctx, func(_ *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		check = feedCheck{sub: sub, state: s, revision: c.revision}
		if !sub.Paused {
			ctx, cleanup = c.registerLocked(ctx, id)
		}
		return nil
	})
	return check, ctx, cleanup, err
}

func (c *Core) Check(ctx context.Context, id string) error {
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return err
	}
	defer done()
	return c.check(ctx, id)
}

func (c *Core) check(ctx context.Context, id string) error {
	check, ctx, cleanup, err := c.beginCheck(ctx, id)
	if err != nil || check.sub.Paused {
		return err
	}
	defer cleanup()
	sub := check.sub
	if c.opts.Feed == nil {
		return c.finishCheck(ctx, check, errors.New("resource source is not configured"))
	}
	resources, err := c.opts.Feed(ctx, sub.Anime.ID, sub.Group.ID)
	if err != nil {
		return c.finishCheck(ctx, check, err)
	}
	// Items keep their keys even when a download is removed. Edits that
	// replace the subscription cancel this check. Always retry pending work.
	for _, r := range resources {
		key := resourceKey(r)
		if _, known := sub.Items[key]; !known || key == "" {
			if err := c.addFeedResources(ctx, sub, resources); err != nil {
				return err
			}
			break
		}
	}
	err = c.flush(ctx, id, false, true)
	return c.finishCheck(ctx, check, err)
}

func (c *Core) addFeedResources(ctx context.Context, sub Subscription, resources []Resource) error {
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return err
	}
	defer release()
	id := sub.ID
	return c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		current, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		if current.Paused || current.Revision != sub.Revision {
			return ErrStale
		}
		for _, r := range resources {
			key := resourceKey(r)
			if key == "" {
				return errors.New("feed resource has no identity")
			}
			if _, known := current.Items[key]; known {
				continue
			}
			hash, _ := ResourceHash(r)
			var alias *Item
			if hash != "" {
				for _, v := range current.Items {
					if v.Hash == hash {
						copy := v
						alias = &copy
						break
					}
				}
			}
			if alias != nil {
				alias.Resource = r
				current.Items[key] = *alias
				continue
			}
			version := ParseReleaseVersion(r.Title)
			if version.Collection {
				current.Items[key] = Item{Resource: r, Hash: hash, Read: true, Status: ItemSkipped, Reason: "自动跳过合集"}
				continue
			}
			m := MatchRelease(r.Title, version, current.Rule)
			item := Item{Resource: r, Hash: hash, Read: !m.Matches, Status: ItemExcluded, Reason: m.Reason}
			if m.Matches {
				item.Status = ItemPending
				item.Reason = "等待提交下载"
				if err := c.enqueue(ctx, tx, s, &current, &item); err != nil {
					return err
				}
			}
			current.Items[key] = item
		}
		s.Subscriptions[id] = current
		return nil
	})
}

func (c *Core) backoff(n int) time.Duration {
	d := c.opts.RetryBase
	for i := 1; i < n && d < c.opts.RetryMax; i++ {
		if d > c.opts.RetryMax/2 {
			return c.opts.RetryMax
		}
		d *= 2
	}
	if d > c.opts.RetryMax {
		return c.opts.RetryMax
	}
	return d
}

func (c *Core) finishCheck(ctx context.Context, check feedCheck, checkErr error) error {
	failure := checkFailure(checkErr)
	var sub Subscription
	err := c.commitTx(ctx, commitChanges{checked: &sub}, func(tx *sql.Tx) error {
		// A fetch or retry can overlap another write, even to a different subscription.
		s := check.state
		if check.revision != c.revision {
			current, err := loadState(ctx, tx)
			if err != nil {
				return err
			}
			s = &current
		}
		id := check.sub.ID
		var ok bool
		sub, ok = s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		if sub.Paused || sub.Revision != check.sub.Revision {
			return ErrStale
		}
		sub.LastCheck = c.opts.Now()
		if failure == nil {
			sub.LastSuccess = sub.LastCheck
			sub.LastError = ""
			sub.Failures = 0
			sub.NextCheck = sub.LastCheck.Add(c.opts.Interval)
		} else {
			sub.LastError = failure.Error()
			sub.Failures++
			sub.NextCheck = sub.LastCheck.Add(c.backoff(sub.Failures))
		}
		s.Subscriptions[id] = sub
		return saveState(ctx, tx, s)
	})
	if err != nil {
		return err
	}
	return checkErr
}

// RetryPending retries saved intents without needing the source to be reachable.
func (c *Core) RetryPending(ctx context.Context) error {
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return err
	}
	defer done()
	return c.flush(ctx, "", false, true)
}

// RetryTask retries a blocked delivery without deleting any payload or
// allocating a new destination.
func (c *Core) RetryTask(ctx context.Context, hash string) error {
	return c.retryTask(ctx, hash, nil)
}

// RetryTaskAfterDeletingConflict validates the confirmed path under the delivery slot.
func (c *Core) RetryTaskAfterDeletingConflict(ctx context.Context, hash, folder, path string, remove func(DownloadTask, string) error) error {
	return c.retryTask(ctx, hash, func(record TaskRecord) error {
		if path == "" || record.UnownedConflictPath() != path || record.Accepted ||
			!record.Task.SharedDirectory || folder == "" || record.ConflictFolder != folder {
			return errors.New("文件冲突已变化，请重新确认")
		}
		return remove(record.Task, path)
	})
}

func (c *Core) retryTask(ctx context.Context, hash string, beforeRetry func(TaskRecord) error) error {
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return err
	}
	defer done()
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return err
	}
	defer release()
	if beforeRetry != nil {
		var record TaskRecord
		err := c.readTablesTx(ctx, func(tx *sql.Tx) error {
			var err error
			record, err = taskByHash(ctx, tx, hash)
			return err
		})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskNotFound
		}
		if err != nil {
			return err
		}
		if err := beforeRetry(record); err != nil {
			return err
		}
	}
	err = c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		record, err := taskByHash(ctx, tx, hash)
		if err != nil {
			return err
		}
		if !record.NeedsManualRetry() {
			return nil
		}
		hasItem := false
		for id, sub := range s.Subscriptions {
			for key, item := range sub.Items {
				if item.Hash != hash || (item.Status != ItemPending && item.Status != ItemDownloaded &&
					(item.Status != ItemSkipped || item.LastError != record.LastError)) {
					continue
				}
				item.Status, item.Read, item.Explicit = ItemPending, false, true
				item.Reason, item.LastError = "等待重新下载", ""
				item.NextRetry = time.Time{}
				sub.Items[key] = item
				hasItem = true
			}
			s.Subscriptions[id] = sub
		}
		record.Accepted = false
		record.Independent = record.Independent || !hasItem
		record.Attempts, record.LastError, record.NextRetry = 0, "", time.Time{}
		record.UnownedFile, record.ConflictPath, record.ConflictFolder = false, "", ""
		return saveTask(ctx, tx, record)
	})
	if err != nil {
		return err
	}
	defer c.signal()
	return c.flushLocked(ctx, "", hash, false, true, &deliverySnapshot{})
}

func (c *Core) flush(ctx context.Context, onlyID string, replay, force bool) error {
	return c.flushFrom(ctx, onlyID, replay, force, &deliverySnapshot{})
}

func (c *Core) flushFrom(ctx context.Context, onlyID string, replay, force bool, snap *deliverySnapshot) error {
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return err
	}
	defer release()
	return c.flushLocked(ctx, onlyID, "", replay, force, snap)
}

type deliverySnapshot struct {
	Subscriptions []Subscription
	Tasks         []TaskRecord
	revision      uint64
}

// Keep deadlines and pending work without retaining the completed library.
// Only startup replay needs accepted tasks with no outstanding error.
func scheduledDelivery(state State) *deliverySnapshot {
	snap := &deliverySnapshot{Subscriptions: make([]Subscription, len(state.Subscriptions))}
	for i, sub := range state.Subscriptions {
		next := &snap.Subscriptions[i]
		*next = Subscription{
			ID: sub.ID, Revision: sub.Revision, Paused: sub.Paused, NextCheck: sub.NextCheck,
		}
		for key, item := range sub.Items {
			if item.Status == ItemPending {
				if next.Items == nil {
					next.Items = make(map[string]Item)
				}
				next.Items[key] = item
			}
		}
	}
	for _, record := range state.Tasks {
		if !record.Accepted || record.Removing || record.LastError != "" {
			snap.Tasks = append(snap.Tasks, record)
		}
	}
	return snap
}

func (snap *deliverySnapshot) refresh(c *Core, replay bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if snap.revision == c.revision {
		return nil
	}
	if !replay && c.deliveryCache != nil {
		*snap = *c.deliveryCache
		snap.revision = c.revision
		return nil
	}
	state, err := c.snapshotLocked(false)
	if err != nil {
		return err
	}
	c.deliveryCache = scheduledDelivery(state)
	*snap = *c.deliveryCache
	if replay {
		snap.Tasks = state.Tasks
	}
	snap.revision = c.revision
	return nil
}

func (snap *deliverySnapshot) alreadyQueued(item Item) bool {
	if !item.Explicit || item.Hash == "" || item.LastError != "" || !item.NextRetry.IsZero() {
		return false
	}
	i, found := slices.BinarySearchFunc(snap.Tasks, item.Hash, func(r TaskRecord, hash string) int {
		return strings.Compare(r.Task.Hash, hash)
	})
	return found && !snap.Tasks[i].Accepted && !snap.Tasks[i].NeedsManualRetry() && !snap.Tasks[i].Removing
}

func (c *Core) flushLocked(ctx context.Context, onlyID, onlyHash string, replay, force bool, snap *deliverySnapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var errs []error
	err := snap.refresh(c, replay)
	if err != nil {
		return err
	}
	for _, sub := range snap.Subscriptions {
		if sub.Paused || (onlyID != "" && sub.ID != onlyID) {
			continue
		}
		for key, item := range sub.Items {
			if item.Status != ItemPending || (onlyHash != "" && item.Hash != onlyHash) {
				continue
			}
			if !force && item.Hash == "" && item.NextRetry.After(c.opts.Now()) {
				continue
			}
			if snap.alreadyQueued(item) {
				continue
			}
			hash := item.Hash
			var resolveErr error
			if hash == "" {
				resolveCtx, cleanup, watchErr := c.watchSubscription(ctx, sub.ID, sub.Revision)
				if watchErr != nil {
					errs = append(errs, watchErr)
					continue
				}
				hash, resolveErr = resolveHashWithClient(resolveCtx, c.httpClient, item.Resource)
				cleanup()
			}
			if resolveErr != nil {
				persistErr := c.transaction(ctx, func(_ *sql.Tx, s *diskState) error {
					current := s.Subscriptions[sub.ID]
					if current.Paused || current.Revision != sub.Revision {
						return ErrStale
					}
					v := current.Items[key]
					v.Attempts++
					v.LastError = resolveErr.Error()
					v.Reason = v.LastError
					v.NextRetry = c.opts.Now().Add(c.backoff(v.Attempts))
					current.Items[key] = v
					s.Subscriptions[sub.ID] = current
					return nil
				})
				if persistErr != nil {
					errs = append(errs, persistErr)
				}
				errs = append(errs, fmt.Errorf("%s: %w", key, resolveErr))
				continue
			}
			err = c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
				current := s.Subscriptions[sub.ID]
				if current.Paused || current.Revision != sub.Revision {
					return ErrStale
				}
				v := current.Items[key]
				if v.Status != ItemPending {
					return nil
				}
				v.Hash = hash
				v.LastError = ""
				v.NextRetry = time.Time{}
				for _, old := range current.Items {
					if !v.Explicit && old.Hash == hash && old.Status != ItemPending {
						v.Status = old.Status
						v.Read = old.Read
						v.Reason = old.Reason
						break
					}
				}
				if v.Status == ItemPending {
					if err := c.enqueue(ctx, tx, s, &current, &v); err != nil {
						return err
					}
				}
				current.Items[key] = v
				s.Subscriptions[sub.ID] = current
				return nil
			})
			if err != nil {
				errs = append(errs, err)
			}
		}
	}
	err = snap.refresh(c, replay)
	if err != nil {
		return err
	}
	if len(snap.Tasks) == 0 {
		return errors.Join(errs...)
	}
	pendingHashes := make(map[string]bool)
	for _, sub := range snap.Subscriptions {
		for _, item := range sub.Items {
			if item.Status == ItemPending && item.Hash != "" {
				pendingHashes[item.Hash] = true
			}
		}
	}
	// Each acceptance still commits separately. Reuse the decoded state within
	// this pass only while its revision matches under the transaction lock.
	var state diskState
	var stateRevision uint64
	loadCurrent := func(tx *sql.Tx) error {
		if stateRevision == c.revision {
			return nil
		}
		current, err := loadState(ctx, tx)
		if err != nil {
			return err
		}
		state, stateRevision = current, c.revision
		return nil
	}
	for _, record := range snap.Tasks {
		if record.Removing || record.NeedsManualRetry() || (onlyHash != "" && record.Task.Hash != onlyHash) {
			continue
		}
		if record.Accepted && !replay && record.LastError == "" {
			continue
		}
		if !force && !record.NextRetry.IsZero() && record.NextRetry.After(c.opts.Now()) {
			continue
		}
		var deliveryCtx context.Context
		var cleanup func()
		if record.Accepted {
			c.mu.Lock()
			if c.closed {
				err = ErrClosed
			} else {
				err = ctx.Err()
			}
			c.mu.Unlock()
			if err != nil {
				return err
			}
			deliveryCtx = ctx
			cleanup = func() {}
		} else {
			err = c.readTablesTx(ctx, func(tx *sql.Tx) error {
				// A concurrent RemoveTask is draining this hash; do not admit it again.
				if c.removing[record.Task.Hash] > 0 {
					return nil
				}
				if err := loadCurrent(tx); err != nil {
					return err
				}
				for _, sub := range state.Subscriptions {
					if sub.Paused || (onlyID != "" && sub.ID != onlyID) {
						continue
					}
					for _, item := range sub.Items {
						if item.Hash == record.Task.Hash && item.Status == ItemPending {
							deliveryCtx, cleanup = c.registerTaskLocked(ctx, sub.ID, record.Task.Hash)
							return nil
						}
					}
				}
				// A reset without a surviving subscription keeps its saved task as an
				// independent intent; it delivers under the caller's context alone.
				if record.Independent && onlyID == "" {
					deliveryCtx, cleanup = c.registerTaskLocked(ctx, "", record.Task.Hash)
				}
				return nil
			})
			if err != nil {
				if cleanup != nil {
					cleanup()
				}
				return err
			}
		}
		if deliveryCtx == nil {
			continue
		}
		if err := deliveryCtx.Err(); err != nil {
			cleanup()
			return err
		}
		task := record.Task
		task.Context = deliveryCtx
		var submitErr error
		if c.opts.Downloader == nil {
			submitErr = errors.New("downloader is not configured")
		} else {
			submitErr = c.opts.Downloader.Ensure(task)
		}
		if err := deliveryCtx.Err(); err != nil {
			cleanup()
			return err
		}
		// Successful replay of an already-accepted task with no pending items
		// or error fields to clear needs no database write.
		if submitErr == nil && record.Accepted && record.LastError == "" && record.NextRetry.IsZero() &&
			!record.UnownedFile && record.ConflictPath == "" && record.ConflictFolder == "" &&
			!pendingHashes[task.Hash] {
			cleanup()
			continue
		}
		var conflictPath string
		var conflictMessage string
		var permanent bool
		var conflict permanentConflict
		if submitErr != nil && errors.As(submitErr, &conflict) && conflict.Permanent() {
			permanent = true
			conflictPath = conflict.ConflictPath()
		}
		updateTask := func(tx *sql.Tx, s *diskState) error {
			latest, err := taskByHash(ctx, tx, task.Hash)
			if err != nil {
				return err
			}
			latest.Attempts++
			if submitErr != nil {
				latest.UnownedFile, latest.ConflictPath, latest.ConflictFolder = false, "", ""
				if permanent {
					var unowned unownedFileConflict
					latest.UnownedFile = errors.As(submitErr, &unowned) && unowned.Unowned()
					latest.ConflictPath = conflictPath
					var located interface{ ConflictFolder() string }
					if latest.UnownedFile && errors.As(submitErr, &located) {
						latest.ConflictFolder = located.ConflictFolder()
					}
					conflictMessage = FileConflictMessage(conflictPath, latest.UnownedFile)
					latest.LastError = conflictMessage
					latest.NextRetry = time.Time{}
				} else {
					latest.LastError = submitErr.Error()
					latest.NextRetry = c.opts.Now().Add(c.backoff(latest.Attempts))
				}
				if s != nil {
					for id, sub := range s.Subscriptions {
						if sub.Paused {
							continue
						}
						for key, item := range sub.Items {
							if item.Hash == task.Hash && item.Status == ItemPending {
								if permanent {
									item.Read = true
									item.Status = ItemSkipped
								}
								item.Reason = latest.LastError
								item.LastError = latest.LastError
								item.Attempts = latest.Attempts
								item.NextRetry = latest.NextRetry
								sub.Items[key] = item
							}
						}
						s.Subscriptions[id] = sub
					}
				}
			} else {
				latest.Accepted = true
				latest.LastError = ""
				latest.NextRetry = time.Time{}
				latest.UnownedFile, latest.ConflictPath, latest.ConflictFolder = false, "", ""
				if s != nil {
					for id, sub := range s.Subscriptions {
						if sub.Paused {
							continue
						}
						for key, item := range sub.Items {
							if item.Hash == task.Hash && item.Status == ItemPending {
								item.Read = true
								item.Status = ItemDownloaded
								item.Reason = "已提交下载"
								item.LastError = ""
								item.NextRetry = time.Time{}
								sub.Items[key] = item
							}
						}
						s.Subscriptions[id] = sub
					}
				}
			}
			return saveTask(ctx, tx, latest)
		}
		if pendingHashes[task.Hash] {
			err = c.writeTx(deliveryCtx, func(tx *sql.Tx) error {
				if err := loadCurrent(tx); err != nil {
					return err
				}
				if err := updateTask(tx, &state); err != nil {
					return err
				}
				return saveState(deliveryCtx, tx, &state)
			})
			if err == nil {
				stateRevision++
			}
		} else {
			err = c.writeTx(deliveryCtx, func(tx *sql.Tx) error {
				return updateTask(tx, nil)
			})
		}
		cleanup()
		if err != nil {
			return err
		}
		if submitErr != nil {
			if permanent {
				errs = append(errs, conflictNotice{message: conflictMessage, cause: submitErr})
			} else {
				errs = append(errs, fmt.Errorf("%s: %w", task.Hash, submitErr))
			}
		}
	}
	return errors.Join(errs...)
}

func (c *Core) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if c.started {
		return nil
	}
	c.started = true
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		var snap deliverySnapshot
		if err := snap.refresh(c, true); err == nil {
			c.recoverTasks(c.ctx, snap.Tasks, true)
		} else {
			// Tombstones can still be recovered if subscription state is unreadable.
			c.recoverRemovals(c.ctx, true)
		}
		_ = c.flushFrom(c.ctx, "", true, true, &snap)
		if c.opts.DisableScheduler {
			return
		}
		c.schedule()
	}()
	return nil
}

func (c *Core) schedule() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
		case <-timer.C:
		}
		if c.ctx.Err() != nil {
			return
		}
		var snap deliverySnapshot
		if err := snap.refresh(c, false); err != nil {
			return
		}
		now := c.opts.Now()
		for _, sub := range snap.Subscriptions {
			if !sub.Paused && !sub.NextCheck.After(now) {
				_ = c.check(c.ctx, sub.ID)
			}
			if c.ctx.Err() != nil {
				return
			}
		}
		if err := snap.refresh(c, false); err != nil {
			return
		}
		c.recoverTasks(c.ctx, snap.Tasks, false)
		_ = c.flushFrom(c.ctx, "", false, false, &snap)
		if err := snap.refresh(c, false); err != nil {
			return
		}
		delay := c.opts.Interval
		activePending := make(map[string]bool)
		for _, sub := range snap.Subscriptions {
			if !sub.Paused {
				d := sub.NextCheck.Sub(c.opts.Now())
				if d < delay {
					delay = d
				}
				for _, item := range sub.Items {
					if item.Status == ItemPending && item.Hash != "" {
						activePending[item.Hash] = true
					}
					if item.Status == ItemPending && item.Hash == "" && !item.NextRetry.IsZero() {
						d := item.NextRetry.Sub(c.opts.Now())
						if d < delay {
							delay = d
						}
					}
				}
			}
		}
		for _, r := range snap.Tasks {
			if r.Removing || r.NeedsManualRetry() {
				continue
			}
			if r.LastError != "" {
				if r.Accepted || r.Independent || activePending[r.Task.Hash] {
					d := r.NextRetry.Sub(c.opts.Now())
					if d < delay {
						delay = d
					}
				}
			}
		}
		if delay < 10*time.Millisecond {
			delay = 10 * time.Millisecond
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(delay)
	}
}
