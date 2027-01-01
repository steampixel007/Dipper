package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
		dir = resolveAnimeDirectory(s, anime)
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
	selected := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		selected[id] = true
	}
	normRule := NormalizeRule(rule)
	known := make(map[string]bool, len(history))
	keys := make([]string, len(history))
	hashes := make([]string, len(history))
	matches := make([]MatchResult, len(history))
	for i, r := range history {
		hash, _ := ResourceHash(r)
		hashes[i] = hash
		key := r.ID
		if key == "" {
			if hash != "" {
				key = hash
			} else {
				key = r.TorrentURL
			}
		}
		if key == "" {
			return result, errors.New("history resource has no identity")
		}
		if known[key] {
			return result, fmt.Errorf("duplicate history resource: %s", key)
		}
		known[key] = true
		keys[i] = key
		if normRule.Version != nil {
			normTitle := Normalize(r.Title)
			version, _ := parseReleaseWithFormat(normTitle, normRule.VersionFormat != 0)
			matches[i] = matchReleaseWithNormalizedRule(normTitle, version, normRule)
		} else if len(normRule.All) == 0 && len(normRule.None) == 0 && len(normRule.Any) == 0 {
			matches[i] = MatchResult{true, "符合条件"}
		} else {
			matches[i] = matchNormalizedTitle(Normalize(r.Title), normRule)
		}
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
		now := c.opts.Now()
		result = Subscription{ID: id, Anime: anime, Group: group, Rule: normRule, Directory: animeDirectory(s, anime), Revision: 1, CreatedAt: now, NextCheck: now.Add(c.opts.Interval), Items: make(map[string]Item, len(history))}
		for i, r := range history {
			key := keys[i]
			m := matches[i]
			item := Item{Resource: r, Hash: hashes[i], Read: true, Status: ItemExcluded, Reason: m.Reason}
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
				if err := c.enqueueWithHint(ctx, tx, s, &result, &item, hashes[i] != ""); err != nil {
					return err
				}
			}
			result.Items[key] = item
		}
		s.Subscriptions[id] = cloneSubscription(result)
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
			s.Subscriptions[id] = cloneSubscription(result)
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
			result = cloneSubscription(current)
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
	return c.enqueueWithHint(ctx, tx, s, sub, item, false)
}

func (c *Core) enqueueWithHint(ctx context.Context, tx *sql.Tx, s *diskState, sub *Subscription, item *Item, magnetVerified bool) error {
	if item.Hash == "" {
		return nil
	}
	record, err := c.taskByHash(ctx, tx, item.Hash)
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
	if !magnetVerified {
		if hash, hashErr := ResourceHash(resource); hashErr != nil || hash != item.Hash {
			resource.Magnet = "magnet:?xt=urn:btih:" + item.Hash
		}
	}
	directory, err := c.groupDirectory(ctx, tx, s, sub)
	if err != nil {
		return err
	}
	return c.saveTask(ctx, tx, TaskRecord{Task: DownloadTask{Hash: item.Hash, AnimeID: sub.Anime.ID, SubscriptionID: sub.ID, Resource: resource, Directory: directory, SharedDirectory: true}})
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

// DownloadExisting records explicit download intents and returns whether they
// were saved, even when a later delivery attempt fails.
func (c *Core) DownloadExisting(ctx context.Context, id string, history []Resource, selectedIDs []string) (bool, error) {
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	resources := make(map[string]Resource, len(history))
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
		if len(selectedIDs) == 0 {
			return errNoChange
		}
		for _, key := range selectedIDs {
			r := resources[key]
			hash, _ := ResourceHash(r)
			magnetVerified := hash != ""
			if old, ok := sub.Items[key]; ok && old.Hash != "" {
				if hash != "" && old.Hash != hash {
					return fmt.Errorf("resource identity changed: %s", key)
				}
				if hash == "" {
					hash = old.Hash
					r.Magnet = "magnet:?xt=urn:btih:" + hash
					magnetVerified = true
				}
			}
			item := Item{Resource: r, Hash: hash, Status: ItemPending, Reason: "主动补下载，等待提交", Explicit: true}
			if hash != "" {
				record, recErr := c.taskByHash(ctx, tx, hash)
				if recErr == nil {
					if record.Removing || record.NeedsManualRetry() {
						record.Accepted, record.Independent = false, false
						record.Removing, record.RemoveRedownload = false, false
						record.Attempts, record.LastError, record.NextRetry = 0, "", time.Time{}
						record.UnownedFile, record.ConflictPath, record.ConflictFolder = false, "", ""
						if err := c.saveTask(ctx, tx, record); err != nil {
							return err
						}
					} else if record.Accepted {
						item.Read = true
						item.Status = ItemDownloaded
						item.Reason = "该 BT 资源已提交"
					}
				} else if errors.Is(recErr, sql.ErrNoRows) {
					resource := item.Resource
					if !magnetVerified {
						resource.Magnet = "magnet:?xt=urn:btih:" + item.Hash
					}
					directory, err := c.groupDirectory(ctx, tx, s, &sub)
					if err != nil {
						return err
					}
					if err := c.saveTask(ctx, tx, TaskRecord{Task: DownloadTask{Hash: item.Hash, AnimeID: sub.Anime.ID, SubscriptionID: sub.ID, Resource: resource, Directory: directory, SharedDirectory: true}}); err != nil {
						return err
					}
				} else {
					return recErr
				}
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
	changed := false
	err := c.transaction(ctx, func(_ *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		if sub.Paused == paused {
			return errNoChange
		}
		c.cancelSubscriptionLocked(id)
		sub.Paused = paused
		sub.Revision++
		if !paused {
			sub.NextCheck = c.opts.Now()
		}
		s.Subscriptions[id] = sub
		changed = true
		return nil
	})
	if err == nil && changed {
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
	return c.removeSubscription(ctx, id, nil)
}

// ExclusiveTaskOwners excludes independent transfers and hashes another
// follow still uses. A skipped or excluded release is not a download intent.
func ExclusiveTaskOwners(tasks []TaskRecord, subscriptions iter.Seq[Subscription]) map[string]string {
	owners := make(map[string]string, len(tasks))
	for sub := range subscriptions {
		for _, item := range sub.Items {
			if item.Hash == "" || (item.Status != ItemDownloaded && item.Status != ItemPending) {
				continue
			}
			if owner, seen := owners[item.Hash]; seen && owner != sub.ID {
				owners[item.Hash] = ""
			} else {
				owners[item.Hash] = sub.ID
			}
		}
	}
	for _, record := range tasks {
		hash := record.Task.Hash
		owner, referenced := owners[hash]
		switch {
		case record.Independent || record.Removing:
			delete(owners, hash)
		case record.Accepted && owner != record.Task.SubscriptionID:
			// A retained download can predate the current follow.
			delete(owners, hash)
		case !record.Accepted && !referenced:
			// Failed admissions may already have been marked skipped.
			owners[hash] = record.Task.SubscriptionID
		}
	}
	return owners
}

// RemoveSubscriptionAndTasks commits cancellation and the confirmed removal
// intents together. The returned bool distinguishes a cleanup error after the
// commit from a rejected confirmation.
func (c *Core) RemoveSubscriptionAndTasks(ctx context.Context, id string, hashes []string, remove func(string) (bool, error)) (bool, error) {
	if id == "" || len(hashes) == 0 || remove == nil {
		return false, ErrStale
	}
	ctx, done, err := c.operation(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	c.mu.Lock()
	c.cancelSubscriptionLocked(id)
	c.mu.Unlock()
	release, err := c.acquireDelivery(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	if _, err := c.removeSubscription(ctx, id, hashes); err != nil {
		return false, err
	}
	var firstErr error
	failed := 0
	for _, hash := range hashes {
		if err := c.finishTaskRemoval(ctx, hash, false, func() (bool, error) { return remove(hash) }); err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if failed > 0 {
		return true, fmt.Errorf("有 %d 个任务未完全清理：%w", failed, firstErr)
	}
	return true, nil
}

func (c *Core) removeSubscription(ctx context.Context, id string, hashes []string) (RemovedSubscription, error) {
	var removed RemovedSubscription
	err := c.transaction(ctx, func(tx *sql.Tx, s *diskState) error {
		sub, ok := s.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		tasks, err := c.tasksInWriteTx(ctx, tx)
		if err != nil {
			return err
		}
		owners := ExclusiveTaskOwners(tasks, maps.Values(s.Subscriptions))
		confirmed := 0
		for _, r := range tasks {
			if owners[r.Task.Hash] != id {
				continue
			}
			if r.Accepted {
				if hashes == nil {
					continue
				}
				// Both the dialog snapshot and the write transaction read in hash order.
				if confirmed >= len(hashes) || hashes[confirmed] != r.Task.Hash {
					return ErrStale
				}
				confirmed++
				r.Removing, r.RemoveRedownload = true, false
				if err := c.saveTask(ctx, tx, r); err != nil {
					return err
				}
				continue
			}
			if err := c.deleteTask(ctx, tx, r.Task.Hash); err != nil {
				return err
			}
			removed.Tasks = append(removed.Tasks, r)
		}
		if confirmed != len(hashes) {
			return ErrStale
		}
		removed.Subscription = sub
		c.cancelSubscriptionLocked(id)
		delete(s.Subscriptions, id)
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
		sub := cloneSubscription(removed.Subscription)
		if sub.ID == "" {
			return ErrNotFound
		}
		if _, exists := s.Subscriptions[sub.ID]; exists {
			return ErrExists
		}
		for _, record := range removed.Tasks {
			if _, err := c.taskByHash(ctx, tx, record.Task.Hash); err == nil {
				return ErrStale
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err := c.saveTask(ctx, tx, record); err != nil {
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
		record, err := c.taskByHash(ctx, tx, hash)
		if err == nil {
			// The tombstone is the durable intent: a crash after this commit
			// leaves a state startup recovery completes.
			record.Removing, record.RemoveRedownload = true, redownload
			return c.saveTask(ctx, tx, record)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		s, err := c.ensureStateInTxLocked(ctx, tx)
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
	return c.finishTaskRemoval(ctx, hash, redownload, remove)
}

func (c *Core) finishTaskRemoval(ctx context.Context, hash string, redownload bool, remove func() (bool, error)) error {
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
	var updates itemUpdates
	err := c.commitTx(ctx, commitChanges{items: &updates}, func(tx *sql.Tx) error {
		found := false
		record, recordErr := c.taskByHash(ctx, tx, hash)
		if recordErr == nil {
			found = true
			if err := c.deleteTask(ctx, tx, hash); err != nil {
				return err
			}
		} else if !errors.Is(recordErr, sql.ErrNoRows) {
			return recordErr
		}
		cached, err := c.ensureStateInTxLocked(ctx, tx)
		if err != nil {
			return err
		}
		hasItem := false
		for id, sub := range cached.Subscriptions {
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
				if err := updates.save(ctx, tx, id, key, item); err != nil {
					return err
				}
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
			return c.saveTask(ctx, tx, record)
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
		latest, err := c.taskByHash(ctx, tx, hash)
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
				latest, err := c.taskByHash(ctx, tx, hash)
				if err != nil {
					return err
				}
				latest.LastError = removeErr.Error()
				latest.Attempts++
				latest.NextRetry = c.opts.Now().Add(c.backoff(latest.Attempts))
				return c.saveTask(ctx, tx, latest)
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
	revision uint64
}

func (c *Core) beginCheck(ctx context.Context, id string) (feedCheck, context.Context, func(), error) {
	var check feedCheck
	var cleanup func()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return check, ctx, nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return check, ctx, nil, err
	}
	s, err := c.ensureStateLocked(ctx)
	if err != nil {
		return check, ctx, nil, err
	}
	sub, ok := s.Subscriptions[id]
	if !ok {
		return check, ctx, nil, ErrNotFound
	}
	check = feedCheck{sub: cloneSubscription(sub), revision: c.stateRevision}
	if !sub.Paused {
		ctx, cleanup = c.registerLocked(ctx, id)
	}
	return check, ctx, cleanup, nil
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
		normRule := NormalizeRule(current.Rule)
		var byHash map[string]Item
		var pairs []Resource
		var covered map[int]bool
		add := func(r Resource) error {
			hash, _ := ResourceHash(r)
			key := r.ID
			if key == "" {
				if hash != "" {
					key = hash
				} else {
					key = r.TorrentURL
				}
			}
			if key == "" {
				return errors.New("feed resource has no identity")
			}
			if _, known := current.Items[key]; known {
				return nil
			}
			var alias *Item
			if hash != "" {
				if byHash == nil {
					byHash = make(map[string]Item, len(current.Items))
					for _, v := range current.Items {
						if v.Hash != "" {
							if _, exists := byHash[v.Hash]; !exists {
								byHash[v.Hash] = v
							}
						}
					}
				}
				if v, ok := byHash[hash]; ok {
					copyItem := v
					alias = &copyItem
				}
			}
			if alias != nil {
				alias.Resource = r
				current.Items[key] = *alias
				return nil
			}
			normTitle := Normalize(r.Title)
			version, episodes := parseReleaseWithFormat(normTitle, normRule.Version != nil && normRule.VersionFormat != 0)
			if episodes.doubleEpisode() {
				// RSS can list the pair before its two individual releases.
				if covered == nil {
					pairs = append(pairs, r)
					return nil
				}
				version.Collection = covered[episodes.first] && covered[episodes.last]
			}
			if version.Collection {
				item := Item{Resource: r, Hash: hash, Read: true, Status: ItemSkipped, Reason: "自动跳过合集"}
				current.Items[key] = item
				if byHash != nil && hash != "" {
					byHash[hash] = item
				}
				return nil
			}
			m := matchReleaseWithNormalizedRule(normTitle, version, normRule)
			item := Item{Resource: r, Hash: hash, Read: true, Status: ItemExcluded, Reason: m.Reason}
			if m.Matches {
				content := ParseReleaseContent(normTitle)
				if content.Automatic() || (episodes.doubleEpisode() && content.Label == "") {
					item.Status, item.Read = ItemPending, false
					item.Reason = "等待提交下载"
				} else {
					item.Status = ItemSkipped
					item.Reason = "待手动选择"
				}
			}
			if item.Status == ItemPending {
				if err := c.enqueueWithHint(ctx, tx, s, &current, &item, hash != ""); err != nil {
					return err
				}
				if episodes.doubleEpisode() && item.Status != ItemSkipped {
					covered[episodes.first], covered[episodes.last] = true, true
				}
			}
			current.Items[key] = item
			if byHash != nil && hash != "" {
				byHash[hash] = item
			}
			return nil
		}
		for _, r := range resources {
			if err := add(r); err != nil {
				return err
			}
		}
		if len(pairs) > 0 {
			covered = coveredEpisodes(current.Items, normRule)
			for _, r := range pairs {
				if err := add(r); err != nil {
					return err
				}
			}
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
	var published *diskState
	err := c.commitTx(ctx, commitChanges{checked: &sub, nextState: &published}, func(tx *sql.Tx) error {
		cached, err := c.ensureStateInTxLocked(ctx, tx)
		if err != nil {
			return err
		}
		id := check.sub.ID
		var ok bool
		sub, ok = cached.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		if sub.Paused || sub.Revision != check.sub.Revision {
			return ErrStale
		}
		next := *cached
		next.Subscriptions = maps.Clone(cached.Subscriptions)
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
		next.Subscriptions[id] = sub
		if err := saveStateUpdate(ctx, tx, id, "", sub.checkUpdate()); err != nil {
			return err
		}
		published = &next
		return nil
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
			record, err = c.taskByHash(ctx, tx, hash)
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
	var updates itemUpdates
	err = c.commitTx(ctx, commitChanges{items: &updates}, func(tx *sql.Tx) error {
		record, err := c.taskByHash(ctx, tx, hash)
		if err != nil {
			return err
		}
		if !record.NeedsManualRetry() {
			return errNoChange
		}
		s, err := c.ensureStateInTxLocked(ctx, tx)
		if err != nil {
			return err
		}
		for id, sub := range s.Subscriptions {
			for key, item := range sub.Items {
				if item.Hash != hash || (item.Status != ItemPending && item.Status != ItemDownloaded &&
					(item.Status != ItemSkipped || item.LastError != record.LastError)) {
					continue
				}
				item.Status, item.Read, item.Explicit = ItemPending, false, true
				item.Reason, item.LastError = "等待重新下载", ""
				item.NextRetry = time.Time{}
				if err := updates.save(ctx, tx, id, key, item); err != nil {
					return err
				}
			}
		}
		record.Accepted = false
		record.Independent = record.Independent || len(updates) == 0
		record.Attempts, record.LastError, record.NextRetry = 0, "", time.Time{}
		record.UnownedFile, record.ConflictPath, record.ConflictFolder = false, "", ""
		return c.saveTask(ctx, tx, record)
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
func scheduledDeliveryFromState(s *diskState, tasks []TaskRecord) *deliverySnapshot {
	snap := &deliverySnapshot{Subscriptions: make([]Subscription, 0, len(s.Subscriptions))}
	for _, sub := range s.Subscriptions {
		next := Subscription{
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
		snap.Subscriptions = append(snap.Subscriptions, next)
	}
	sort.Slice(snap.Subscriptions, func(i, j int) bool { return snap.Subscriptions[i].ID < snap.Subscriptions[j].ID })
	for _, record := range tasks {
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
	tx, err := c.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := c.ensureStateInTxLocked(context.Background(), tx)
	if err != nil {
		return err
	}
	tasks, err := c.tasksLocked(tx)
	if err != nil {
		return err
	}
	c.deliveryCache = scheduledDeliveryFromState(s, tasks)
	*snap = *c.deliveryCache
	if replay {
		snap.Tasks = slices.Clone(tasks)
	}
	snap.revision = c.revision
	return nil
}

func (snap *deliverySnapshot) alreadyQueued(item Item) bool {
	if item.Hash == "" || item.LastError != "" || !item.NextRetry.IsZero() {
		return false
	}
	i, found := slices.BinarySearchFunc(snap.Tasks, item.Hash, compareTaskHash)
	return found && !snap.Tasks[i].Accepted && !snap.Tasks[i].NeedsManualRetry() && !snap.Tasks[i].Removing
}

type pendingItemRef struct {
	subID string
	key   string
}

func buildPendingByHash(s *diskState) map[string][]pendingItemRef {
	var out map[string][]pendingItemRef
	for id, sub := range s.Subscriptions {
		if sub.Paused {
			continue
		}
		for key, item := range sub.Items {
			if item.Status == ItemPending && item.Hash != "" {
				if out == nil {
					out = make(map[string][]pendingItemRef)
				}
				out[item.Hash] = append(out[item.Hash], pendingItemRef{subID: id, key: key})
			}
		}
	}
	return out
}

type pendingResolve struct {
	sub        Subscription
	key        string
	item       Item
	hash       string
	data       []byte
	watchErr   error
	resolveErr error
}

func (c *Core) commitResolution(ctx context.Context, entry *pendingResolve) error {
	var updates itemUpdates
	var published *diskState
	return c.commitTx(ctx, commitChanges{items: &updates, nextState: &published}, func(tx *sql.Tx) error {
		cached, err := c.ensureStateInTxLocked(ctx, tx)
		if err != nil {
			return err
		}
		sub, ok := cached.Subscriptions[entry.sub.ID]
		if !ok || sub.Paused || sub.Revision != entry.sub.Revision {
			return ErrStale
		}
		item := sub.Items[entry.key]
		if item.Status != ItemPending {
			return errNoChange
		}
		if entry.resolveErr != nil {
			item.Attempts++
			item.LastError = entry.resolveErr.Error()
			item.Reason = item.LastError
			item.NextRetry = c.opts.Now().Add(c.backoff(item.Attempts))
			return updates.save(ctx, tx, sub.ID, entry.key, item)
		}
		item.Hash = entry.hash
		item.LastError = ""
		item.NextRetry = time.Time{}
		if !item.Explicit {
			for _, old := range sub.Items {
				if old.Hash == item.Hash && old.Status != ItemPending {
					item.Status, item.Read, item.Reason = old.Status, old.Read, old.Reason
					return updates.save(ctx, tx, sub.ID, entry.key, item)
				}
			}
		}

		// Enqueue can allocate the group's first directory. Only that structural
		// change needs a private copy and a full checkpoint.
		state := cached
		if cached.Anime[sub.Anime.ID].GroupDirectories[sub.Group.ID] == "" {
			next := cloneDiskState(*cached)
			state = &next
		}
		if err := c.enqueue(ctx, tx, state, &sub, &item); err != nil {
			return err
		}
		if state != cached && state.Anime[sub.Anime.ID].GroupDirectories[sub.Group.ID] != "" {
			state.Subscriptions[sub.ID].Items[entry.key] = item
			published = state
			return saveState(ctx, tx, state)
		}
		return updates.save(ctx, tx, sub.ID, entry.key, item)
	})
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
	const maxConcurrentMetadata = 4
	var resolvedTorrents map[string][]byte
	now := c.opts.Now()

	var toResolve []pendingResolve
	for _, sub := range snap.Subscriptions {
		if sub.Paused || (onlyID != "" && sub.ID != onlyID) {
			continue
		}
		keys := make([]string, 0, len(sub.Items))
		for key := range sub.Items {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			item := sub.Items[key]
			if item.Status != ItemPending || (onlyHash != "" && item.Hash != onlyHash) {
				continue
			}
			if !force && !item.NextRetry.IsZero() && item.NextRetry.After(now) {
				continue
			}
			if snap.alreadyQueued(item) {
				continue
			}
			toResolve = append(toResolve, pendingResolve{sub: sub, key: key, item: item, hash: item.Hash})
		}
	}
	var needHTTP []int
	for i := range toResolve {
		if toResolve[i].hash == "" {
			if h, hashErr := ResourceHash(toResolve[i].item.Resource); hashErr == nil {
				toResolve[i].hash = h
			} else {
				needHTTP = append(needHTTP, i)
			}
		}
	}
	runResolve := func(entry *pendingResolve) {
		resolveCtx, cleanup, watchErr := c.watchSubscription(ctx, entry.sub.ID, entry.sub.Revision)
		if watchErr != nil {
			entry.watchErr = watchErr
			return
		}
		entry.hash, entry.data, entry.resolveErr = resolveResourceWithClient(resolveCtx, c.httpClient, entry.item.Resource)
		cleanup()
	}
	if len(needHTTP) == 1 {
		runResolve(&toResolve[needHTTP[0]])
	} else if len(needHTTP) > 1 {
		workers := min(maxConcurrentMetadata, len(needHTTP))
		var nextIdx atomic.Int32
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for {
					pos := int(nextIdx.Add(1) - 1)
					if pos >= len(needHTTP) {
						return
					}
					runResolve(&toResolve[needHTTP[pos]])
				}
			})
		}
		wg.Wait()
	}
	for i := range toResolve {
		entry := &toResolve[i]
		if entry.watchErr != nil {
			errs = append(errs, entry.watchErr)
			continue
		}
		if len(entry.data) > 0 && entry.hash != "" {
			if resolvedTorrents == nil {
				resolvedTorrents = make(map[string][]byte)
			}
			resolvedTorrents[entry.hash] = entry.data
		}
		if err := c.commitResolution(ctx, entry); err != nil {
			errs = append(errs, err)
		}
		if entry.resolveErr != nil {
			errs = append(errs, fmt.Errorf("%s: %w", entry.key, entry.resolveErr))
		}
	}
	err = snap.refresh(c, replay)
	if err != nil {
		return err
	}
	if len(snap.Tasks) == 0 {
		return errors.Join(errs...)
	}
	var pendingHashes map[string]bool
	for _, sub := range snap.Subscriptions {
		for _, item := range sub.Items {
			if item.Status == ItemPending && item.Hash != "" {
				if pendingHashes == nil {
					pendingHashes = make(map[string]bool)
				}
				pendingHashes[item.Hash] = true
			}
		}
	}
	var pendingByHash map[string][]pendingItemRef
	var indexStateRev uint64
	ensurePendingIndexLocked := func(s *diskState) {
		if indexStateRev == c.stateRevision {
			return
		}
		pendingByHash = buildPendingByHash(s)
		indexStateRev = c.stateRevision
	}
	var prefetchedErr map[string]error
	if prefetcher, ok := c.opts.Downloader.(TorrentPrefetcher); ok {
		type prefetchJob struct {
			task     DownloadTask
			ctx      context.Context
			cleanup  func()
			data     []byte
			err      error
			canceled bool
		}
		var jobs []prefetchJob
		checkNow := c.opts.Now()
		for _, record := range snap.Tasks {
			if record.Accepted || record.Removing || record.NeedsManualRetry() || (onlyHash != "" && record.Task.Hash != onlyHash) {
				continue
			}
			if !force && !record.NextRetry.IsZero() && record.NextRetry.After(checkNow) {
				continue
			}
			if record.Task.Resource.TorrentURL == "" || len(resolvedTorrents[record.Task.Hash]) > 0 {
				continue
			}
			jobs = append(jobs, prefetchJob{task: record.Task})
		}
		if len(jobs) >= 2 {
			var active []prefetchJob
			c.mu.Lock()
			if !c.closed && ctx.Err() == nil {
				var s *diskState
				s, err = c.ensureStateLocked(ctx)
				if err == nil {
					ensurePendingIndexLocked(s)
					for _, job := range jobs {
						if c.removing[job.task.Hash] > 0 {
							continue
						}
						for _, ref := range pendingByHash[job.task.Hash] {
							if onlyID != "" && ref.subID != onlyID {
								continue
							}
							sub, exists := s.Subscriptions[ref.subID]
							if !exists || sub.Paused {
								continue
							}
							if item, exists := sub.Items[ref.key]; exists && item.Hash == job.task.Hash && item.Status == ItemPending {
								job.ctx, job.cleanup = c.registerTaskLocked(ctx, sub.ID, job.task.Hash)
								break
							}
						}
						if job.ctx == nil && onlyID == "" {
							for _, record := range snap.Tasks {
								if record.Task.Hash == job.task.Hash && record.Independent {
									job.ctx, job.cleanup = c.registerTaskLocked(ctx, "", job.task.Hash)
									break
								}
							}
						}
						if job.ctx != nil {
							active = append(active, job)
						}
					}
				}
			}
			c.mu.Unlock()
			if len(active) >= 2 {
				workers := min(maxConcurrentMetadata, len(active))
				var nextIdx atomic.Int32
				var wg sync.WaitGroup
				for range workers {
					wg.Go(func() {
						for {
							pos := int(nextIdx.Add(1) - 1)
							if pos >= len(active) {
								return
							}
							job := &active[pos]
							job.data, job.err = prefetcher.PrefetchTorrent(job.ctx, job.task)
							job.canceled = job.ctx.Err() != nil
							job.cleanup()
						}
					})
				}
				wg.Wait()
				for _, job := range active {
					if len(job.data) > 0 {
						if resolvedTorrents == nil {
							resolvedTorrents = make(map[string][]byte)
						}
						resolvedTorrents[job.task.Hash] = job.data
					} else if job.err != nil && !job.canceled {
						if prefetchedErr == nil {
							prefetchedErr = make(map[string]error)
						}
						prefetchedErr[job.task.Hash] = job.err
					}
				}
			} else {
				for _, job := range active {
					job.cleanup()
				}
			}
		}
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
			c.mu.Lock()
			if c.closed {
				err = ErrClosed
			} else if ctxErr := ctx.Err(); ctxErr != nil {
				err = ctxErr
			} else if c.removing[record.Task.Hash] == 0 {
				var s *diskState
				s, err = c.ensureStateLocked(ctx)
				if err == nil {
					ensurePendingIndexLocked(s)
					for _, ref := range pendingByHash[record.Task.Hash] {
						if onlyID != "" && ref.subID != onlyID {
							continue
						}
						sub, ok := s.Subscriptions[ref.subID]
						if !ok || sub.Paused {
							continue
						}
						if item, ok := sub.Items[ref.key]; ok && item.Hash == record.Task.Hash && item.Status == ItemPending {
							deliveryCtx, cleanup = c.registerTaskLocked(ctx, sub.ID, record.Task.Hash)
							break
						}
					}
					// A reset without a surviving subscription keeps its saved task as an
					// independent intent; it delivers under the caller's context alone.
					if deliveryCtx == nil && record.Independent && onlyID == "" {
						deliveryCtx, cleanup = c.registerTaskLocked(ctx, "", record.Task.Hash)
					}
				}
			}
			c.mu.Unlock()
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
		if data := resolvedTorrents[task.Hash]; len(data) > 0 {
			task.Torrent = data
		} else if pErr, failed := prefetchedErr[task.Hash]; failed {
			task.TorrentErr = pErr
		}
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
		var updates itemUpdates
		err = c.commitTx(deliveryCtx, commitChanges{items: &updates}, func(tx *sql.Tx) error {
			latest, err := c.taskByHash(ctx, tx, task.Hash)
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
			} else {
				latest.Accepted = true
				latest.LastError = ""
				latest.NextRetry = time.Time{}
				latest.UnownedFile, latest.ConflictPath, latest.ConflictFolder = false, "", ""
			}
			if pendingHashes[task.Hash] {
				cached, err := c.ensureStateInTxLocked(ctx, tx)
				if err != nil {
					return err
				}
				ensurePendingIndexLocked(cached)
				for _, ref := range pendingByHash[task.Hash] {
					sub, ok := cached.Subscriptions[ref.subID]
					if !ok || sub.Paused {
						continue
					}
					item, ok := sub.Items[ref.key]
					if !ok || item.Hash != task.Hash || item.Status != ItemPending {
						continue
					}
					if submitErr != nil {
						if permanent {
							item.Read = true
							item.Status = ItemSkipped
						}
						item.Reason = latest.LastError
						item.LastError = latest.LastError
						item.Attempts = latest.Attempts
						item.NextRetry = latest.NextRetry
					} else {
						item.Read = true
						item.Status = ItemDownloaded
						item.Reason = "已提交下载"
						item.LastError = ""
						item.NextRetry = time.Time{}
					}
					if err := updates.save(deliveryCtx, tx, ref.subID, ref.key, item); err != nil {
						return err
					}
				}
			}
			return c.saveTask(ctx, tx, latest)
		})
		cleanup()
		if err != nil {
			return err
		}
		if len(updates) > 0 {
			if submitErr == nil || permanent {
				delete(pendingByHash, task.Hash)
			}
			indexStateRev++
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
	var snap deliverySnapshot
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
		now = c.opts.Now()
		delay := c.opts.Interval
		var activePending map[string]bool
		for _, sub := range snap.Subscriptions {
			if !sub.Paused {
				d := sub.NextCheck.Sub(now)
				if d < delay {
					delay = d
				}
				for _, item := range sub.Items {
					if item.Status == ItemPending && item.Hash != "" {
						if activePending == nil {
							activePending = make(map[string]bool)
						}
						activePending[item.Hash] = true
					}
					if item.Status == ItemPending && item.Hash == "" && !item.NextRetry.IsZero() {
						d := item.NextRetry.Sub(now)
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
					d := r.NextRetry.Sub(now)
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
