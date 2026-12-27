package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// CheckUpdate is independent of a subscription's rule, resources and watch records.
type CheckUpdate struct {
	ID          string
	LastCheck   time.Time
	LastSuccess time.Time
	NextCheck   time.Time
	LastError   string
	Failures    int
}

func (s Subscription) checkUpdate() CheckUpdate {
	return CheckUpdate{
		ID: s.ID, LastCheck: s.LastCheck, LastSuccess: s.LastSuccess,
		NextCheck: s.NextCheck, LastError: s.LastError, Failures: s.Failures,
	}
}

func (c *Core) CheckStatus(id string) (CheckUpdate, error) {
	var result CheckUpdate
	err := c.readTx(context.Background(), func(_ *sql.Tx, state *diskState) error {
		sub, ok := state.Subscriptions[id]
		if !ok {
			return ErrNotFound
		}
		result = sub.checkUpdate()
		return nil
	})
	return result, err
}

type itemUpdate struct {
	subID, key string
	item       Item
}

// The cache is private to c.mu. Stage replacements until the task and all
// matching items have committed, so a rollback leaves every reader untouched.
type itemUpdates []itemUpdate

func (updates *itemUpdates) save(ctx context.Context, tx *sql.Tx, id, key string, item Item) error {
	if err := saveStateUpdate(ctx, tx, id, key, item); err != nil {
		return err
	}
	*updates = append(*updates, itemUpdate{subID: id, key: key, item: item})
	return nil
}

// Resource keys are non-empty. The empty key stores the latest check for the
// subscription. A full checkpoint folds in and clears both kinds atomically.
func saveStateUpdate(ctx context.Context, tx *sql.Tx, id, key string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO core_state_updates(subscription_id,item_key,body)
		VALUES(?,?,?) ON CONFLICT(subscription_id,item_key) DO UPDATE SET body=excluded.body`, id, key, body)
	return err
}

func loadStateUpdates(ctx context.Context, tx *sql.Tx, state *diskState) error {
	rows, err := tx.QueryContext(ctx, `SELECT subscription_id,item_key,body FROM core_state_updates`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, key string
		var body sql.RawBytes
		if err := rows.Scan(&id, &key, &body); err != nil {
			return err
		}
		sub, ok := state.Subscriptions[id]
		if !ok {
			return fmt.Errorf("unknown subscription %q", id)
		}
		if key == "" {
			var check CheckUpdate
			if err := json.Unmarshal(body, &check); err != nil {
				return err
			}
			if check.ID != id {
				return fmt.Errorf("invalid check for subscription %q", id)
			}
			sub.LastCheck, sub.LastSuccess, sub.NextCheck = check.LastCheck, check.LastSuccess, check.NextCheck
			sub.LastError, sub.Failures = check.LastError, check.Failures
			state.Subscriptions[id] = sub
			continue
		}
		var item Item
		if err := json.Unmarshal(body, &item); err != nil {
			return err
		}
		if previous, ok := sub.Items[key]; !ok || previous.Resource != item.Resource || item.Status == "" {
			return fmt.Errorf("invalid item %q for subscription %q", key, id)
		}
		sub.Items[key] = item
	}
	return rows.Err()
}

type progressCommit struct {
	revision uint64
	updates  []WatchUpdate
}

type checkCommit struct {
	revision uint64
	update   CheckUpdate
}

// Playback can write a file and its task separately. Keep both commits even
// when a series of feed checks lands between them. Checks replace one another
// for the same subscription and never change the set of subscriptions.
type refreshHistory struct {
	since    uint64
	progress [2]progressCommit
	checks   map[string]checkCommit
}

func (h *refreshHistory) record(revision uint64, changes commitChanges) {
	switch {
	case changes.progress != nil && len(*changes.progress) > 0:
		h.since = max(h.since, h.progress[0].revision)
		h.progress[0], h.progress[1] = h.progress[1], progressCommit{revision, *changes.progress}
	case changes.checked != nil:
		if h.checks == nil {
			h.checks = make(map[string]checkCommit)
		}
		h.checks[changes.checked.ID] = checkCommit{revision, changes.checked.checkUpdate()}
	default:
		*h = refreshHistory{since: revision}
	}
}

func (h *refreshHistory) after(revision, current uint64) Refresh {
	result := Refresh{Revision: current}
	for _, commit := range h.progress {
		if commit.revision > revision {
			result.Progress = append(result.Progress, commit.updates...)
		}
	}
	for _, commit := range h.checks {
		if commit.revision > revision {
			result.Checks = append(result.Checks, commit.update)
		}
	}
	return result
}
