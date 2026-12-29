package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"
)

func normalizeWatchKey(taskHash, fileKey string) (string, string, error) {
	hash := strings.ToLower(strings.TrimSpace(taskHash))
	if hash == "" {
		return "", "", errors.New("empty task hash")
	}
	key := strings.TrimSpace(filepath.ToSlash(fileKey))
	return hash, key, nil
}

func watchByKey(ctx context.Context, tx *sql.Tx, taskHash, fileKey string) (WatchRecord, bool, error) {
	var body []byte
	var rec WatchRecord
	err := tx.QueryRowContext(ctx, `SELECT body FROM core_watch WHERE task_hash=? AND file_key=?`, taskHash, fileKey).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return WatchRecord{TaskHash: taskHash, FileKey: fileKey}, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	if err := json.Unmarshal(body, &rec); err != nil {
		return rec, false, err
	}
	rec.TaskHash = taskHash
	rec.FileKey = fileKey
	return rec, true, nil
}

func saveWatchRecord(ctx context.Context, tx *sql.Tx, rec WatchRecord) error {
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO core_watch(task_hash,file_key,body) VALUES(?,?,?) ON CONFLICT(task_hash,file_key) DO UPDATE SET body=excluded.body`, rec.TaskHash, rec.FileKey, body)
	return err
}

func compareWatch(record WatchRecord, key WatchTarget) int {
	if record.TaskHash != key.TaskHash {
		return strings.Compare(record.TaskHash, key.TaskHash)
	}
	return strings.Compare(record.FileKey, key.FileKey)
}

func queryWatch(ctx context.Context, tx *sql.Tx, key WatchTarget) (WatchRecord, error) {
	record, exists, err := watchByKey(ctx, tx, key.TaskHash, key.FileKey)
	if err == nil && !exists {
		return WatchRecord{}, sql.ErrNoRows
	}
	return record, err
}

func readWatchRecords(ctx context.Context, tx *sql.Tx) ([]WatchRecord, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM core_watch`).Scan(&count); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	return queryWatchRecords(ctx, tx, count, `SELECT body FROM core_watch ORDER BY task_hash, file_key`)
}

func (c *Core) WatchRecordsForTask(ctx context.Context, taskHash string) ([]WatchRecord, error) {
	hash, _, err := normalizeWatchKey(taskHash, "")
	if err != nil {
		return nil, err
	}
	var records []WatchRecord
	err = c.readTablesTx(ctx, func(tx *sql.Tx) error {
		var err error
		records, err = queryWatchRecords(ctx, tx, 0, `SELECT body FROM core_watch WHERE task_hash=? ORDER BY file_key`, hash)
		return err
	})
	return records, err
}

func queryWatchRecords(ctx context.Context, tx *sql.Tx, count int, query string, args ...any) ([]WatchRecord, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []WatchRecord
	if count > 0 {
		records = make([]WatchRecord, 0, count)
	}
	var b sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		records = append(records, WatchRecord{})
		if err := json.Unmarshal(b, &records[len(records)-1]); err != nil {
			return nil, err
		}
	}
	return records, rows.Err()
}

// RecordWatchProgress updates playback position and optionally marks the entry
// watched. Existing completion timestamps are preserved, and an already-watched
// entry stays watched when replayed unless explicitly marked unwatched.
func (c *Core) RecordWatchProgress(ctx context.Context, taskHash, fileKey string, positionSec, durationSec float64, watched bool) error {
	hash, key, err := normalizeWatchKey(taskHash, fileKey)
	if err != nil {
		return err
	}
	if math.IsNaN(positionSec) || math.IsInf(positionSec, 0) || positionSec < 0 {
		positionSec = 0
	}
	if math.IsNaN(durationSec) || math.IsInf(durationSec, 0) || durationSec < 0 {
		durationSec = 0
	}
	now := c.opts.Now()
	progress := make([]WatchUpdate, 1)
	return c.commitTx(ctx, commitChanges{progress: &progress}, func(tx *sql.Tx) error {
		rec, _, err := watchByKey(ctx, tx, hash, key)
		if err != nil {
			return err
		}
		rec.LastPlayedAt = now
		if durationSec > 0 {
			rec.DurationSec = durationSec
		}
		if watched {
			rec.Watched = true
			rec.WatchedAt = now
			rec.PositionSec = 0
		} else if !rec.Watched {
			rec.PositionSec = positionSec
		}
		progress[0].WatchRecord = rec
		return saveWatchRecord(ctx, tx, rec)
	})
}

// SetWatched explicitly marks one task or file watched or unwatched, clearing
// any saved mid-episode resume position.
func (c *Core) SetWatched(ctx context.Context, taskHash, fileKey string, watched bool) error {
	hash, key, err := normalizeWatchKey(taskHash, fileKey)
	if err != nil {
		return err
	}
	now := c.opts.Now()
	progress := make([]WatchUpdate, 1)
	return c.commitTx(ctx, commitChanges{progress: &progress}, func(tx *sql.Tx) error {
		rec, _, err := watchByKey(ctx, tx, hash, key)
		if err != nil {
			return err
		}
		rec.Watched = watched
		rec.PositionSec = 0
		if watched {
			rec.WatchedAt = now
		} else {
			rec.WatchedAt = time.Time{}
		}
		progress[0].WatchRecord = rec
		return saveWatchRecord(ctx, tx, rec)
	})
}

// WatchTarget identifies one task-level (FileKey == "") or file-level watch
// entry for atomic batch updates.
type WatchTarget struct {
	TaskHash string
	FileKey  string
}

// SetWatchedBatch atomically marks multiple task-level entries watched or
// unwatched in one transaction.
func (c *Core) SetWatchedBatch(ctx context.Context, taskHashes []string, watched bool) error {
	if len(taskHashes) == 0 {
		return nil
	}
	targets := make([]WatchTarget, 0, len(taskHashes))
	for _, h := range taskHashes {
		targets = append(targets, WatchTarget{TaskHash: h})
	}
	return c.SetWatchedTargets(ctx, targets, watched)
}

// SetWatchedTargets atomically marks multiple task-level or file-level entries
// watched or unwatched in one transaction.
func (c *Core) SetWatchedTargets(ctx context.Context, targets []WatchTarget, watched bool) error {
	_, err := c.SetWatchedTargetsWithUndo(ctx, targets, watched)
	return err
}

type WatchChange struct {
	Before  WatchRecord
	After   WatchRecord
	Existed bool
}

func watchByKeyStmt(ctx context.Context, stmt *sql.Stmt, taskHash, fileKey string) (WatchRecord, bool, error) {
	var body []byte
	var rec WatchRecord
	err := stmt.QueryRowContext(ctx, taskHash, fileKey).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return WatchRecord{TaskHash: taskHash, FileKey: fileKey}, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	if err := json.Unmarshal(body, &rec); err != nil {
		return rec, false, err
	}
	rec.TaskHash = taskHash
	rec.FileKey = fileKey
	return rec, true, nil
}

func saveWatchRecordStmt(ctx context.Context, stmt *sql.Stmt, rec WatchRecord) error {
	body, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = stmt.ExecContext(ctx, rec.TaskHash, rec.FileKey, body)
	return err
}

func (c *Core) SetWatchedTargetsWithUndo(ctx context.Context, targets []WatchTarget, watched bool) ([]WatchChange, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	seen := make(map[WatchTarget]struct{}, len(targets))
	clean := make([]WatchTarget, 0, len(targets))
	for _, t := range targets {
		hash, key, err := normalizeWatchKey(t.TaskHash, t.FileKey)
		if err != nil {
			continue
		}
		target := WatchTarget{TaskHash: hash, FileKey: key}
		if _, ok := seen[target]; ok {
			continue
		}
		seen[target] = struct{}{}
		clean = append(clean, target)
	}
	if len(clean) == 0 {
		return nil, nil
	}
	now := c.opts.Now()
	changes := make([]WatchChange, 0, len(clean))
	progress := make([]WatchUpdate, len(clean))
	err := c.commitTx(ctx, commitChanges{progress: &progress}, func(tx *sql.Tx) error {
		if len(clean) == 1 {
			t := clean[0]
			rec, existed, err := watchByKey(ctx, tx, t.TaskHash, t.FileKey)
			if err != nil {
				return err
			}
			before := rec
			rec.Watched = watched
			rec.PositionSec = 0
			if watched {
				rec.WatchedAt = now
			} else {
				rec.WatchedAt = time.Time{}
			}
			if err := saveWatchRecord(ctx, tx, rec); err != nil {
				return err
			}
			changes = append(changes, WatchChange{Before: before, After: rec, Existed: existed})
			progress[0].WatchRecord = rec
			return nil
		}
		selStmt, err := tx.PrepareContext(ctx, `SELECT body FROM core_watch WHERE task_hash=? AND file_key=?`)
		if err != nil {
			return err
		}
		defer selStmt.Close()
		upStmt, err := tx.PrepareContext(ctx, `INSERT INTO core_watch(task_hash,file_key,body) VALUES(?,?,?) ON CONFLICT(task_hash,file_key) DO UPDATE SET body=excluded.body`)
		if err != nil {
			return err
		}
		defer upStmt.Close()
		for i, t := range clean {
			rec, existed, err := watchByKeyStmt(ctx, selStmt, t.TaskHash, t.FileKey)
			if err != nil {
				return err
			}
			before := rec
			rec.Watched = watched
			rec.PositionSec = 0
			if watched {
				rec.WatchedAt = now
			} else {
				rec.WatchedAt = time.Time{}
			}
			if err := saveWatchRecordStmt(ctx, upStmt, rec); err != nil {
				return err
			}
			changes = append(changes, WatchChange{Before: before, After: rec, Existed: existed})
			progress[i].WatchRecord = rec
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}

// Matches ignores completion metadata, which may be recorded asynchronously.
func (change WatchChange) Matches(record WatchRecord) bool {
	after := change.After
	return record.TaskHash == after.TaskHash && record.FileKey == after.FileKey &&
		record.PositionSec == after.PositionSec && record.DurationSec == after.DurationSec &&
		record.Watched == after.Watched && record.WatchedAt.Equal(after.WatchedAt) &&
		record.LastPlayedAt.Equal(after.LastPlayedAt)
}

// RestoreWatchedTargets preserves subsequent playback changes, including all
// related file records of any task whose playback state has changed.
func (c *Core) RestoreWatchedTargets(ctx context.Context, changes []WatchChange) (int, error) {
	skipped := map[string]bool{}
	var progress []WatchUpdate
	err := c.commitTx(ctx, commitChanges{progress: &progress}, func(tx *sql.Tx) error {
		if len(changes) == 0 {
			return errNoChange
		}
		selStmt, err := tx.PrepareContext(ctx, `SELECT body FROM core_watch WHERE task_hash=? AND file_key=?`)
		if err != nil {
			return err
		}
		defer selStmt.Close()
		var upStmt, delStmt *sql.Stmt
		defer func() {
			if upStmt != nil {
				upStmt.Close()
			}
			if delStmt != nil {
				delStmt.Close()
			}
		}()
		current := make([]WatchRecord, len(changes))
		for i, change := range changes {
			rec, exists, err := watchByKeyStmt(ctx, selStmt, change.After.TaskHash, change.After.FileKey)
			if err != nil {
				return err
			}
			current[i] = rec
			if !exists || !change.Matches(rec) {
				skipped[rec.TaskHash] = true
			}
		}
		progress = make([]WatchUpdate, 0, len(changes))
		for i, change := range changes {
			rec := current[i]
			if skipped[rec.TaskHash] {
				continue
			}
			before := change.Before
			before.CompletedAt = rec.CompletedAt
			deleted := !change.Existed && before.CompletedAt.IsZero()
			if !deleted {
				if upStmt == nil {
					upStmt, err = tx.PrepareContext(ctx, `INSERT INTO core_watch(task_hash,file_key,body) VALUES(?,?,?) ON CONFLICT(task_hash,file_key) DO UPDATE SET body=excluded.body`)
					if err != nil {
						return err
					}
				}
				if err := saveWatchRecordStmt(ctx, upStmt, before); err != nil {
					return err
				}
			} else {
				if delStmt == nil {
					delStmt, err = tx.PrepareContext(ctx, `DELETE FROM core_watch WHERE task_hash=? AND file_key=?`)
					if err != nil {
						return err
					}
				}
				if _, err := delStmt.ExecContext(ctx, rec.TaskHash, rec.FileKey); err != nil {
					return err
				}
			}
			if deleted {
				before = WatchRecord{TaskHash: rec.TaskHash, FileKey: rec.FileKey}
			}
			progress = append(progress, WatchUpdate{WatchRecord: before, Deleted: deleted})
		}
		if len(progress) == 0 {
			return errNoChange
		}
		return nil
	})
	return len(skipped), err
}

// RecordTaskCompleted persists the first completion timestamp for each task
// hash without disturbing existing watch progress or watched flags.
func (c *Core) RecordTaskCompleted(ctx context.Context, taskHashes []string) error {
	if len(taskHashes) == 0 {
		return nil
	}
	now := c.opts.Now()
	var progress []WatchUpdate
	return c.commitTx(ctx, commitChanges{progress: &progress}, func(tx *sql.Tx) error {
		if len(taskHashes) == 1 {
			hash := strings.ToLower(strings.TrimSpace(taskHashes[0]))
			if hash == "" {
				return errNoChange
			}
			rec, _, err := watchByKey(ctx, tx, hash, "")
			if err != nil {
				return err
			}
			if !rec.CompletedAt.IsZero() {
				return errNoChange
			}
			rec.CompletedAt = now
			progress = []WatchUpdate{{WatchRecord: rec}}
			return saveWatchRecord(ctx, tx, rec)
		}
		selStmt, err := tx.PrepareContext(ctx, `SELECT body FROM core_watch WHERE task_hash=? AND file_key=?`)
		if err != nil {
			return err
		}
		defer selStmt.Close()
		var upStmt *sql.Stmt
		defer func() {
			if upStmt != nil {
				upStmt.Close()
			}
		}()
		seen := make(map[string]struct{}, len(taskHashes))
		for _, raw := range taskHashes {
			hash := strings.ToLower(strings.TrimSpace(raw))
			if hash == "" {
				continue
			}
			if _, ok := seen[hash]; ok {
				continue
			}
			seen[hash] = struct{}{}
			rec, _, err := watchByKeyStmt(ctx, selStmt, hash, "")
			if err != nil {
				return err
			}
			if !rec.CompletedAt.IsZero() {
				continue
			}
			rec.CompletedAt = now
			if upStmt == nil {
				upStmt, err = tx.PrepareContext(ctx, `INSERT INTO core_watch(task_hash,file_key,body) VALUES(?,?,?) ON CONFLICT(task_hash,file_key) DO UPDATE SET body=excluded.body`)
				if err != nil {
					return err
				}
			}
			if err := saveWatchRecordStmt(ctx, upStmt, rec); err != nil {
				return err
			}
			progress = append(progress, WatchUpdate{WatchRecord: rec})
		}
		if len(progress) == 0 {
			return errNoChange
		}
		return nil
	})
}
