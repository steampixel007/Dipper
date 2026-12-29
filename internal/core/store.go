package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/steampixel007/Dipper/internal/proxy"
	_ "modernc.org/sqlite"
)

type Core struct {
	db            *sql.DB
	opts          Options
	mu            sync.Mutex
	revision      uint64
	stateRevision uint64
	stateCache    *diskState
	tasks         rowCache[string, TaskRecord]
	watch         rowCache[WatchTarget, WatchRecord]
	// Readers may still be using an earlier snapshot after we publish a new one.
	deliveryCache *deliverySnapshot
	updates       refreshHistory
	// delivery is the single slot that serializes every admission and removal.
	// A transaction that records or forgets a task holds it until the intent
	// has been submitted, so a removal's finalize can never land between an
	// intent's transaction and its delivery.
	delivery   chan struct{}
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	closed     bool
	started    bool
	closeDone  chan struct{}
	closeErr   error
	wake       chan struct{}
	active     map[*subscriptionOperation]struct{}
	removing   map[string]int
	httpClient *http.Client
}

type subscriptionOperation struct {
	id     string
	hash   string
	cancel context.CancelFunc
}

func (c *Core) registerLocked(ctx context.Context, id string) (context.Context, func()) {
	return c.registerTaskLocked(ctx, id, "")
}

func (c *Core) registerTaskLocked(ctx context.Context, id, hash string) (context.Context, func()) {
	child, cancel := context.WithCancel(ctx)
	op := &subscriptionOperation{id: id, hash: hash, cancel: cancel}
	c.active[op] = struct{}{}
	return child, func() { cancel(); c.mu.Lock(); delete(c.active, op); c.mu.Unlock() }
}

func (c *Core) cancelSubscriptionLocked(id string) {
	for op := range c.active {
		if op.id == id {
			op.cancel()
		}
	}
}

func (c *Core) watchSubscription(ctx context.Context, id string, revision uint64) (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s, err := c.ensureStateLocked(ctx)
	if err != nil {
		return nil, nil, err
	}
	sub, ok := s.Subscriptions[id]
	if !ok {
		return nil, nil, ErrNotFound
	}
	if sub.Paused || sub.Revision != revision {
		return nil, nil, ErrStale
	}
	child, cleanup := c.registerLocked(ctx, id)
	return child, cleanup, nil
}

type diskState struct {
	Settings      Settings
	Anime         map[string]AnimeRecord
	Subscriptions map[string]Subscription
}

func cloneSettings(s Settings) Settings {
	if len(s.TrackerLists) > 0 {
		lists := make([]TrackerList, len(s.TrackerLists))
		for i, list := range s.TrackerLists {
			list.Trackers = slices.Clone(list.Trackers)
			lists[i] = list
		}
		s.TrackerLists = lists
	}
	s.DisabledTrackers = slices.Clone(s.DisabledTrackers)
	return s
}

func cloneRule(r Rule) Rule {
	r.All = slices.Clone(r.All)
	r.None = slices.Clone(r.None)
	if len(r.Any) > 0 {
		anyCopy := make([][]string, len(r.Any))
		for i, g := range r.Any {
			anyCopy[i] = slices.Clone(g)
		}
		r.Any = anyCopy
	}
	if r.Version != nil {
		v := *r.Version
		r.Version = &v
	}
	return r
}

func cloneAnimeRecord(a AnimeRecord) AnimeRecord {
	if a.GroupDirectories != nil {
		a.GroupDirectories = maps.Clone(a.GroupDirectories)
	}
	return a
}

func cloneSubscription(sub Subscription) Subscription {
	sub.Rule = cloneRule(sub.Rule)
	if sub.Items != nil {
		sub.Items = maps.Clone(sub.Items)
	}
	return sub
}

func cloneDiskState(s diskState) diskState {
	out := diskState{
		Settings:      cloneSettings(s.Settings),
		Anime:         make(map[string]AnimeRecord, len(s.Anime)),
		Subscriptions: make(map[string]Subscription, len(s.Subscriptions)),
	}
	for k, a := range s.Anime {
		out.Anime[k] = cloneAnimeRecord(a)
	}
	for k, sub := range s.Subscriptions {
		out.Subscriptions[k] = cloneSubscription(sub)
	}
	return out
}

func normalizeLoadedState(s *diskState) {
	if s.Anime == nil {
		s.Anime = map[string]AnimeRecord{}
	}
	if s.Subscriptions == nil {
		s.Subscriptions = map[string]Subscription{}
	}
}

func Open(path string, opts Options) (*Core, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Interval <= 0 {
		opts.Interval = 15 * time.Minute
	}
	if opts.RetryBase <= 0 {
		opts.RetryBase = time.Minute
	}
	if opts.RetryMax <= 0 {
		opts.RetryMax = time.Hour
	}
	useDefaultRoot := opts.DownloadRoot == ""
	if useDefaultRoot {
		var err error
		opts.DownloadRoot, err = DefaultDownloadRoot()
		if err != nil {
			return nil, err
		}
	}
	root, err := filepath.Abs(opts.DownloadRoot)
	if err != nil {
		return nil, err
	}
	opts.DownloadRoot = root
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithCancel(context.Background())
	c := &Core{db: db, opts: opts, ctx: ctx, cancel: cancel, delivery: make(chan struct{}, 1), closeDone: make(chan struct{}), wake: make(chan struct{}, 1), active: make(map[*subscriptionOperation]struct{}), removing: make(map[string]int), revision: 1, stateRevision: 1, httpClient: newTorrentHTTPClient()}
	_, err = db.Exec(`PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
		CREATE TABLE IF NOT EXISTS core_state (id INTEGER PRIMARY KEY CHECK(id=1), body BLOB NOT NULL);
		CREATE TABLE IF NOT EXISTS core_state_updates (
			subscription_id TEXT NOT NULL, item_key TEXT NOT NULL, body BLOB NOT NULL,
			PRIMARY KEY(subscription_id,item_key)
		) WITHOUT ROWID;
		CREATE TABLE IF NOT EXISTS core_tasks (hash TEXT PRIMARY KEY, body BLOB NOT NULL);
		CREATE TABLE IF NOT EXISTS core_watch (task_hash TEXT NOT NULL, file_key TEXT NOT NULL, body BLOB NOT NULL, PRIMARY KEY(task_hash, file_key));
		PRAGMA user_version=1;`)
	if err == nil {
		initial := diskState{Settings: Settings{DownloadRoot: root, UploadLimitBytes: 1024 * 1024}, Anime: map[string]AnimeRecord{}, Subscriptions: map[string]Subscription{}}
		body, _ := json.Marshal(initial)
		_, err = db.Exec(`INSERT OR IGNORE INTO core_state(id,body) VALUES(1,?)`, body)
	}
	if err != nil {
		cancel()
		db.Close()
		return nil, err
	}
	if useDefaultRoot {
		home, homeErr := os.UserHomeDir()
		if homeErr == nil {
			legacy := filepath.Join(home, "Downloads", "Dipper")
			var needsMigration bool
			c.mu.Lock()
			s, loadErr := c.ensureStateLocked(ctx)
			if loadErr == nil {
				needsMigration = filepath.Clean(s.Settings.DownloadRoot) == legacy
			}
			c.mu.Unlock()
			err = loadErr
			if err == nil && needsMigration {
				err = c.transaction(ctx, func(_ *sql.Tx, state *diskState) error {
					if filepath.Clean(state.Settings.DownloadRoot) == legacy {
						state.Settings.DownloadRoot = root
					}
					return nil
				})
			}
			if err != nil {
				cancel()
				db.Close()
				return nil, err
			}
		}
	}
	return c, nil
}

func (c *Core) operation(ctx context.Context) (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, nil, ErrClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.ctx, cancel)
	if c.ctx.Err() != nil {
		cancel()
	}
	c.wg.Add(1)
	return child, func() { stop(); cancel(); c.wg.Done() }, nil
}

func loadState(ctx context.Context, tx *sql.Tx) (diskState, error) {
	var body []byte
	var state diskState
	if err := tx.QueryRowContext(ctx, `SELECT body FROM core_state WHERE id=1`).Scan(&body); err != nil {
		return state, err
	}
	if err := json.Unmarshal(body, &state); err != nil {
		return state, err
	}
	normalizeLoadedState(&state)
	if err := loadStateUpdates(ctx, tx, &state); err != nil {
		return diskState{}, fmt.Errorf("read subscription updates: %w", err)
	}
	return state, nil
}

func (c *Core) ensureStateLocked(ctx context.Context) (*diskState, error) {
	if c.stateCache != nil {
		return c.stateCache, nil
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	s, err := loadState(ctx, tx)
	if err != nil {
		return nil, err
	}
	c.stateCache = &s
	return c.stateCache, nil
}

func (c *Core) ensureStateInTxLocked(ctx context.Context, tx *sql.Tx) (*diskState, error) {
	if c.stateCache != nil {
		return c.stateCache, nil
	}
	s, err := loadState(ctx, tx)
	if err != nil {
		return nil, err
	}
	c.stateCache = &s
	return c.stateCache, nil
}

var errNoChange = errors.New("no state change")

func (c *Core) readTablesTx(ctx context.Context, fn func(*sql.Tx) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(tx)
}

func (c *Core) readTx(ctx context.Context, fn func(*sql.Tx, *diskState) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := c.ensureStateLocked(ctx)
	if err != nil {
		return err
	}
	return fn(nil, s)
}

func (c *Core) writeTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return c.commitTx(ctx, commitChanges{}, fn)
}

// The zero value invalidates both projections. Publish narrower changes only
// after SQLite has committed, while readers are still excluded.
type commitChanges struct {
	progress  *[]WatchUpdate
	checked   *Subscription
	nextState **diskState
	items     *itemUpdates
}

func (c *Core) commitTx(ctx context.Context, changes commitChanges, fn func(*sql.Tx) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		if errors.Is(err, errNoChange) {
			return nil
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.revision++
	if changes.nextState != nil && *changes.nextState != nil {
		c.stateCache = *changes.nextState
		c.stateRevision++
	}
	if changes.items != nil && len(*changes.items) > 0 {
		for _, update := range *changes.items {
			c.stateCache.Subscriptions[update.subID].Items[update.key] = update.item
		}
		c.stateRevision++
	}
	c.updates.record(c.revision, changes)
	if changes.progress != nil && len(*changes.progress) > 0 {
		for _, update := range *changes.progress {
			c.watch.invalidate(WatchTarget{TaskHash: update.TaskHash, FileKey: update.FileKey})
		}
		return nil
	}
	if changes.checked != nil && c.deliveryCache != nil {
		next := *c.deliveryCache
		next.Subscriptions = slices.Clone(next.Subscriptions)
		for i := range next.Subscriptions {
			if next.Subscriptions[i].ID == changes.checked.ID {
				next.Subscriptions[i].NextCheck = changes.checked.NextCheck
				c.deliveryCache = &next
				return nil
			}
		}
	}
	c.deliveryCache = nil
	return nil
}

func (c *Core) transaction(ctx context.Context, fn func(*sql.Tx, *diskState) error) error {
	var published *diskState
	return c.commitTx(ctx, commitChanges{nextState: &published}, func(tx *sql.Tx) error {
		cached, err := c.ensureStateInTxLocked(ctx, tx)
		if err != nil {
			return err
		}
		next := cloneDiskState(*cached)
		if err = fn(tx, &next); err != nil {
			return err
		}
		if err := saveState(ctx, tx, &next); err != nil {
			return err
		}
		published = &next
		return nil
	})
}

func saveState(ctx context.Context, tx *sql.Tx, state *diskState) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE core_state SET body=? WHERE id=1`, body); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM core_state_updates`)
	return err
}

func (c *Core) taskByHash(ctx context.Context, tx *sql.Tx, hash string) (TaskRecord, error) {
	if _, dirty := c.tasks.dirty[hash]; c.tasks.rows != nil && !dirty {
		i, found := slices.BinarySearchFunc(c.tasks.rows, hash, compareTaskHash)
		if !found {
			return TaskRecord{}, sql.ErrNoRows
		}
		return c.tasks.rows[i], nil
	}
	return queryTask(ctx, tx, hash)
}

func queryTask(ctx context.Context, tx *sql.Tx, hash string) (TaskRecord, error) {
	var body []byte
	var r TaskRecord
	err := tx.QueryRowContext(ctx, `SELECT body FROM core_tasks WHERE hash=?`, hash).Scan(&body)
	if err == nil {
		err = decodeTask(hash, body, &r)
	}
	return r, err
}

func decodeTask(hash string, body []byte, record *TaskRecord) error {
	if err := json.Unmarshal(body, record); err != nil {
		return err
	}
	if record.Task.Hash != hash {
		return fmt.Errorf("invalid task hash for %q", hash)
	}
	return nil
}

func (c *Core) saveTask(ctx context.Context, tx *sql.Tx, r TaskRecord) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	c.tasks.invalidate(r.Task.Hash)
	_, err = tx.ExecContext(ctx, `INSERT INTO core_tasks(hash,body) VALUES(?,?) ON CONFLICT(hash) DO UPDATE SET body=excluded.body`, r.Task.Hash, body)
	return err
}

func (c *Core) deleteTask(ctx context.Context, tx *sql.Tx, hash string) error {
	c.tasks.invalidate(hash)
	_, err := tx.ExecContext(ctx, `DELETE FROM core_tasks WHERE hash=?`, hash)
	return err
}

// Only read transactions refill the cache. Invalidating even on rollback is
// safe: the next read sees the last committed row, including JSON defaults.
type rowCache[K comparable, R any] struct {
	rows  []R
	dirty map[K]struct{}
}

func (cache *rowCache[K, R]) invalidate(key K) {
	if cache.rows == nil {
		return
	}
	if cache.dirty == nil {
		cache.dirty = make(map[K]struct{})
	}
	cache.dirty[key] = struct{}{}
}

// The returned rows are borrowed under c.mu. Snapshots escaping the lock
// must own their slices. Large batches use one ordered scan instead of
// repeatedly moving the tail of the slice on insert and delete.
func (cache *rowCache[K, R]) load(ctx context.Context, tx *sql.Tx,
	all func(context.Context, *sql.Tx) ([]R, error),
	one func(context.Context, *sql.Tx, K) (R, error),
	compare func(R, K) int,
) ([]R, error) {
	if cache.rows == nil || len(cache.dirty) > min(64, len(cache.rows)/4) {
		rows, err := all(ctx, tx)
		if err != nil {
			return nil, err
		}
		cache.rows = rows
		cache.dirty = nil
		return rows, nil
	}
	for key := range cache.dirty {
		record, err := one(ctx, tx, key)
		i, found := slices.BinarySearchFunc(cache.rows, key, compare)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if found {
				cache.rows = slices.Delete(cache.rows, i, i+1)
			}
		case err != nil:
			return nil, err
		case found:
			cache.rows[i] = record
		default:
			cache.rows = slices.Insert(cache.rows, i, record)
		}
		delete(cache.dirty, key)
	}
	return cache.rows, nil
}

func (c *Core) tasksLocked(tx *sql.Tx) ([]TaskRecord, error) {
	return c.tasks.load(context.Background(), tx, readTasks, queryTask, compareTaskHash)
}

func compareTaskHash(record TaskRecord, hash string) int {
	return strings.Compare(record.Task.Hash, hash)
}

// Writers may see uncommitted changes, so only borrow a clean cache.
func (c *Core) tasksInWriteTx(ctx context.Context, tx *sql.Tx) ([]TaskRecord, error) {
	if c.tasks.rows != nil && len(c.tasks.dirty) == 0 {
		return c.tasks.rows, nil
	}
	return readTasks(ctx, tx)
}

func readTasks(ctx context.Context, tx *sql.Tx) ([]TaskRecord, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM core_tasks`).Scan(&count); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT hash,body FROM core_tasks ORDER BY hash`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := make([]TaskRecord, 0, count)
	var hash string
	var b sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&hash, &b); err != nil {
			return nil, err
		}
		tasks = append(tasks, TaskRecord{})
		if err := decodeTask(hash, b, &tasks[len(tasks)-1]); err != nil {
			return nil, err
		}
	}
	return tasks, rows.Err()
}

func (c *Core) Snapshot() (State, error) {
	c.mu.Lock()
	out, err := c.snapshotLocked(true)
	c.mu.Unlock()
	if err == nil {
		sortState(&out)
	}
	return out, err
}

// SnapshotSince returns nil when no transaction has committed since revision.
// The revision belongs to this Core instance; zero requests the initial state.
func (c *Core) SnapshotSince(revision uint64) (*State, uint64, error) {
	c.mu.Lock()
	state, next, err := c.snapshotSinceLocked(revision)
	c.mu.Unlock()
	if err == nil && state != nil {
		sortState(state)
	}
	return state, next, err
}

type WatchUpdate struct {
	WatchRecord
	Deleted bool
}

type Refresh struct {
	Revision uint64
	State    *State
	Progress []WatchUpdate
	Checks   []CheckUpdate
}

// RefreshSince returns ordered watch changes and the latest check per
// subscription. Any gap or structural change requires a complete snapshot.
func (c *Core) RefreshSince(revision uint64) (Refresh, error) {
	c.mu.Lock()
	if !c.closed && revision != 0 && revision < c.revision && revision >= c.updates.since {
		res := c.updates.after(revision, c.revision)
		c.mu.Unlock()
		return res, nil
	}
	state, next, err := c.snapshotSinceLocked(revision)
	c.mu.Unlock()
	if err == nil && state != nil {
		sortState(state)
	}
	return Refresh{Revision: next, State: state}, err
}

func sortState(out *State) {
	sort.Slice(out.Anime, func(i, j int) bool { return out.Anime[i].Anime.ID < out.Anime[j].Anime.ID })
	sort.Slice(out.Subscriptions, func(i, j int) bool { return out.Subscriptions[i].ID < out.Subscriptions[j].ID })
}

func (c *Core) snapshotSinceLocked(revision uint64) (*State, uint64, error) {
	if c.closed {
		return nil, revision, ErrClosed
	}
	if revision == c.revision {
		return nil, revision, nil
	}
	state, err := c.snapshotLocked(true)
	if err != nil {
		return nil, revision, err
	}
	return &state, c.revision, nil
}

func (c *Core) snapshotLocked(includeWatch bool) (State, error) {
	var out State
	if c.closed {
		return out, ErrClosed
	}
	tx, err := c.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	s, err := c.ensureStateInTxLocked(context.Background(), tx)
	if err != nil {
		return out, err
	}
	out.Settings = cloneSettings(s.Settings)
	out.Anime = make([]AnimeRecord, 0, len(s.Anime))
	for _, a := range s.Anime {
		out.Anime = append(out.Anime, cloneAnimeRecord(a))
	}
	out.Subscriptions = make([]Subscription, 0, len(s.Subscriptions))
	for _, sub := range s.Subscriptions {
		out.Subscriptions = append(out.Subscriptions, cloneSubscription(sub))
	}
	tasks, err := c.tasksLocked(tx)
	if err != nil {
		return out, err
	}
	out.Tasks = slices.Clone(tasks)
	if includeWatch {
		records, err := c.watch.load(context.Background(), tx, readWatchRecords, queryWatch, compareWatch)
		if err != nil {
			return out, err
		}
		out.Watch = slices.Clone(records)
	}
	return out, nil
}

func (c *Core) GetSettings() (Settings, error) {
	var out Settings
	err := c.readTx(context.Background(), func(_ *sql.Tx, s *diskState) error {
		out = cloneSettings(s.Settings)
		return nil
	})
	return out, err
}

func (c *Core) Subscriptions() ([]Subscription, error) {
	var out []Subscription
	err := c.readTx(context.Background(), func(_ *sql.Tx, s *diskState) error {
		out = make([]Subscription, 0, len(s.Subscriptions))
		for _, sub := range s.Subscriptions {
			out = append(out, cloneSubscription(sub))
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, err
}

func (c *Core) ListTasks() ([]TaskRecord, error) {
	var out []TaskRecord
	err := c.readTablesTx(context.Background(), func(tx *sql.Tx) error {
		tasks, err := c.tasksLocked(tx)
		out = slices.Clone(tasks)
		return err
	})
	return out, err
}

func (c *Core) Anime() ([]AnimeRecord, error) {
	var out []AnimeRecord
	err := c.readTx(context.Background(), func(_ *sql.Tx, s *diskState) error {
		out = make([]AnimeRecord, 0, len(s.Anime))
		for _, a := range s.Anime {
			out = append(out, cloneAnimeRecord(a))
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Anime.ID < out[j].Anime.ID })
	return out, err
}
func (c *Core) SetSettings(s Settings) error { return c.UpdateSettings(context.Background(), s) }

func (c *Core) UpdateSettings(ctx context.Context, settings Settings) error {
	if strings.TrimSpace(settings.DownloadRoot) == "" || settings.UploadLimitBytes < 0 {
		return errors.New("invalid download root or upload limit")
	}
	if settings.SeedMinutes < -1 || settings.SeedMinutes > int64(math.MaxInt64)/int64(time.Minute) {
		return errors.New("invalid seeding duration")
	}
	if settings.DownloadLimit < 0 || settings.DownloadLimit > MaxDownloadLimit {
		return errors.New("同时下载任务数超出范围")
	}
	if err := proxy.Validate(settings.ProxyMode, settings.ProxyURL); err != nil {
		return err
	}
	if err := ValidateSeedRatio(settings.SeedRatio); err != nil {
		return err
	}
	if err := ValidateTrackers(settings.ExtraTrackers); err != nil {
		return err
	}
	if err := validateTrackerLists(settings.TrackerLists); err != nil {
		return err
	}
	if err := validateDisabledTrackers(settings.DisabledTrackers); err != nil {
		return err
	}

	root, err := filepath.Abs(settings.DownloadRoot)
	if err != nil {
		return err
	}
	settings.DownloadRoot = root
	return c.transaction(ctx, func(_ *sql.Tx, s *diskState) error { s.Settings = settings; return nil })
}

func safeName(title string) string {
	name := strings.Map(func(r rune) rune {
		if r < 32 {
			return '_'
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			return '_'
		}
		return r
	}, title)
	name = strings.Trim(name, " .")
	if name == "" {
		name = "番剧"
	}
	stemPart, _, _ := strings.Cut(name, ".")
	stem := strings.ToUpper(stemPart)
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || (len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9') {
		name = "_" + name
	}
	if len(name) > 160 {
		name = name[:160]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	return strings.TrimRight(name, " .")
}

func resolveAnimeDirectory(s *diskState, a Anime) string {
	if existing, ok := s.Anime[a.ID]; ok {
		return existing.Directory
	}
	name := safeName(a.Title)
	dir := filepath.Join(s.Settings.DownloadRoot, name)
	for _, v := range s.Anime {
		if strings.EqualFold(v.Directory, dir) {
			h := sha256.Sum256([]byte(a.ID))
			dir = filepath.Join(s.Settings.DownloadRoot, fmt.Sprintf("%s [%s]", name, hex.EncodeToString(h[:])))
			break
		}
	}
	return dir
}

func animeDirectory(s *diskState, a Anime) string {
	if existing, ok := s.Anime[a.ID]; ok {
		return existing.Directory
	}
	dir := resolveAnimeDirectory(s, a)
	s.Anime[a.ID] = AnimeRecord{Anime: a, Directory: dir}
	return dir
}

func (c *Core) groupDirectory(ctx context.Context, tx *sql.Tx, s *diskState, sub *Subscription) (string, error) {
	anime := s.Anime[sub.Anime.ID]
	if dir := anime.GroupDirectories[sub.Group.ID]; dir != "" {
		return dir, nil
	}
	tasks, err := c.tasksInWriteTx(ctx, tx)
	if err != nil {
		return "", err
	}
	used := make(map[string]bool)
	for _, dir := range anime.GroupDirectories {
		used[strings.ToLower(dir)] = true
	}
	for _, task := range tasks {
		used[strings.ToLower(task.Task.Directory)] = true
	}
	title := sub.Group.Name
	if strings.Trim(title, " .") == "" {
		title = "字幕组"
	}
	name := safeName(title)
	dir := filepath.Join(sub.Directory, name)
	for suffix := 2; used[strings.ToLower(dir)]; suffix++ {
		dir = filepath.Join(sub.Directory, fmt.Sprintf("%s [%d]", name, suffix))
	}
	if anime.GroupDirectories == nil {
		anime.GroupDirectories = make(map[string]string)
	}
	anime.GroupDirectories[sub.Group.ID] = dir
	s.Anime[sub.Anime.ID] = anime
	return dir, nil
}

func (c *Core) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Core) Close() error {
	c.mu.Lock()
	if c.closed {
		done := c.closeDone
		c.mu.Unlock()
		<-done
		return c.closeErr
	}
	c.closed = true
	c.cancel()
	c.mu.Unlock()
	c.wg.Wait()
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
	c.closeErr = c.db.Close()
	close(c.closeDone)
	return c.closeErr
}
