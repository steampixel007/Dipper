// Package downloader embeds the BitTorrent client and owns durable transfer intent.
package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"github.com/steampixel007/Dipper/internal/proxy"
	"golang.org/x/time/rate"
)

type Config struct {
	DataDir       string
	DeferRestore  bool
	UploadLimit   int64 // Bytes per second; zero selects the default 1 MiB/s, negative means unlimited.
	DownloadLimit int
	// SeedTarget is the seeding-time stop target: positive minutes, or -1 to
	// seed without a time limit (the ratio target still applies). Zero and
	// any other negative value select the default one hour.
	SeedTarget time.Duration
	// RatioTarget is the share-ratio stop target: a positive multiple of the
	// downloaded size, -1 to stop only on seeding time, zero for the default
	// 1:1.
	RatioTarget float64
	// ExtraTrackers are user-configured announce URLs appended after the
	// task's own tiers.
	ExtraTrackers []string
	// RemoteTrackers are announce URLs from the automatically refreshed
	// public list, appended after the user tier.
	RemoteTrackers   []string
	DisabledTrackers []string
}

type PrefetchedTorrent struct {
	Data []byte
	Err  error
}

type Task struct {
	ID         string             `json:"id"`
	Magnet     string             `json:"magnet,omitempty"`
	TorrentURL string             `json:"torrent_url,omitempty"`
	Folder     string             `json:"folder"`
	Shared     bool               `json:"shared,omitempty"`
	Prefetched *PrefetchedTorrent `json:"-"`
	Context    context.Context    `json:"-"`
}

type Snapshot struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	InfoHash        string  `json:"info_hash"`
	Folder          string  `json:"folder"`
	Status          string  `json:"status"`
	Error           string  `json:"error,omitempty"`
	ConflictPath    string  `json:"conflict_path,omitempty"`
	ConflictFolder  string  `json:"conflict_folder,omitempty"`
	UnownedFile     bool    `json:"unowned_file,omitempty"`
	TotalBytes      int64   `json:"total_bytes"`
	CompletedBytes  int64   `json:"completed_bytes"`
	DownloadedBytes int64   `json:"downloaded_bytes"`
	UploadedBytes   int64   `json:"uploaded_bytes"`
	DownloadSpeed   int64   `json:"download_speed"`
	UploadSpeed     int64   `json:"upload_speed"`
	SeedingSeconds  int64   `json:"seeding_seconds"`
	Progress        float64 `json:"progress"`
	Complete        bool    `json:"complete"`
	Paused          bool    `json:"paused"`
	ManuallyStopped bool    `json:"manually_stopped"`
	AutoStopped     bool    `json:"auto_stopped"`
}

// DownloadedFile is one file of a finished task that exists on disk.
type DownloadedFile struct {
	Path string
	Size int64
}

const (
	StatusQueued      = "queued"
	StatusMetadata    = "metadata"
	StatusDownloading = "downloading"
	StatusSeeding     = "seeding"
	StatusPaused      = "paused"
	StatusStopped     = "stopped"
	StatusCompleted   = "completed"
	StatusError       = "error"
)

var (
	ErrClosed        = errors.New("download engine is closed")
	ErrNotFound      = errors.New("download task not found")
	ErrRemoveCleanup = errors.New("download task removed but cleanup failed")
)

type savedTask struct {
	Task
	Policy         policyState `json:"policy"`
	Name           string      `json:"name"`
	InfoHash       string      `json:"info_hash"`
	TotalBytes     int64       `json:"total_bytes"`
	CompletedBytes int64       `json:"completed_bytes"`
	Complete       bool        `json:"complete"`
	AppliedExtra   []string    `json:"applied_extra,omitempty"`
	AppliedRemote  []string    `json:"applied_remote,omitempty"`
	AppliedBuiltin []string    `json:"applied_builtin,omitempty"`
}

type checkpoint struct {
	Version  int         `json:"version"`
	Tasks    []savedTask `json:"tasks"`
	Removing []savedTask `json:"removing,omitempty"`
}

type entry struct {
	savedTask
	torrent         *torrent.Torrent
	storage         *diskStorage
	failure         atomic.Pointer[taskFailure]
	generation      atomic.Uint64
	previous        observation
	hasInfo         bool
	metadataSaved   bool
	requested       bool
	downSpeed       int64
	upSpeed         int64
	err             error
	appliedTrackers trackerTiers
	queueOrder      uint64
	transfer        transferMode
	idleDownload    time.Duration
	startCancel     context.CancelFunc
	startGeneration uint64
}

type Engine struct {
	mu                 sync.Mutex
	client             *torrent.Client
	completion         storage.PieceCompletion
	limiter            *rate.Limiter
	dir                string
	tasks              map[string]*entry
	active             map[string]*entry
	tasksByHash        map[string]*entry
	ctx                context.Context
	cancel             context.CancelFunc
	done               chan struct{}
	closed             bool
	closeErr           error
	suspended          bool
	network            *bool
	now                func() time.Time
	awake              func() time.Duration
	online             func() bool
	seedTarget         time.Duration
	ratioTarget        float64
	extraTrackers      []string
	remoteTrackers     []string
	disabledTrackers   []string
	checkpointErr      error
	savedCheckpoint    checkpoint
	saveMu             sync.Mutex
	writtenSeq         uint64
	checkpointSeq      uint64
	savedCheckpointSeq uint64
	lastCheckpointAt   time.Time
	checkpointInterval time.Duration
	ownership          *ownership
	removals           map[string]*entry
	downloadLimit      int
	handleBudget       handleBudget
	queueTail          uint64
	httpClient         *http.Client
	restoreOnce        sync.Once
	restoreDone        chan struct{}
}

var torrentHTTPClient = newTorrentHTTPClient()

func newTorrentHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:               proxy.Func,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}
}

const defaultCheckpointInterval = 20 * time.Second

func New(config Config) (*Engine, error) {
	return newEngine(config, nil)
}

func newEngine(config Config, configure func(*torrent.ClientConfig)) (_ *Engine, err error) {
	if strings.TrimSpace(config.DataDir) == "" {
		return nil, errors.New("download state directory is required")
	}
	dir, err := filepath.Abs(config.DataDir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	}
	ratio := config.RatioTarget
	if ratio != seedRatioUnlimited && ratio <= 0 {
		ratio = 1
	}
	e := &Engine{dir: dir, tasks: make(map[string]*entry), active: make(map[string]*entry), tasksByHash: make(map[string]*entry), removals: make(map[string]*entry), done: make(chan struct{}), now: time.Now, awake: awakeTime, online: networkAvailable, seedTarget: config.SeedTarget, ratioTarget: ratio, extraTrackers: normalizeTrackers(config.ExtraTrackers), remoteTrackers: normalizeTrackers(config.RemoteTrackers), disabledTrackers: normalizeTrackers(config.DisabledTrackers), httpClient: newTorrentHTTPClient()}
	e.downloadLimit = effectiveDownloadLimit(config.DownloadLimit)
	e.ctx, e.cancel = context.WithCancel(context.Background())
	defer func() {
		if err != nil {
			e.cancel()
			if e.client != nil {
				e.client.Close()
			}
			if e.completion != nil {
				e.completion.Close()
			}
			if e.httpClient != nil {
				e.httpClient.CloseIdleConnections()
			}
		}
	}()
	pieces := filepath.Join(dir, "pieces")
	if err = os.MkdirAll(pieces, 0o700); err != nil {
		return nil, fmt.Errorf("create piece checkpoint directory: %w", err)
	}
	completion, err := storage.NewDefaultPieceCompletionForDir(pieces)
	if err != nil {
		return nil, fmt.Errorf("open piece checkpoint: %w", err)
	}
	e.completion = completion
	e.ownership, err = openOwnership(dir)
	if err != nil {
		return nil, err
	}
	if err = e.load(); err != nil {
		return nil, err
	}
	claimsAdded := false
	for _, task := range e.tasks {
		added, restoreErr := e.restoreClaimBatched(task)
		if restoreErr != nil && !ignorableRestoreClaim(task, restoreErr) {
			return nil, restoreErr
		}
		if added {
			claimsAdded = true
		}
	}
	if claimsAdded {
		e.ownership.mu.Lock()
		saveErr := e.ownership.save()
		e.ownership.mu.Unlock()
		if saveErr != nil {
			return nil, fmt.Errorf("save file ownership: %w", saveErr)
		}
	}
	for id, claim := range e.ownership.claims {
		if e.tasks[id] == nil && e.removals[id] == nil {
			e.removals[id] = &entry{savedTask: savedTask{Task: Task{ID: id, Folder: claim.Folder, Shared: true}}}
		}
	}
	if len(e.removals) > 0 {
		if err := e.saveLocked(); err != nil {
			return nil, err
		}
	}
	for _, task := range e.removals {
		_ = e.cleanupLocked(task)
	}
	limit := config.UploadLimit
	if limit == 0 {
		limit = 1 << 20
	}
	e.limiter = rate.NewLimiter(uploadRate(limit), 32<<10)
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dir
	cfg.DefaultStorage = noStorage{}
	cfg.ListenPort = 0
	cfg.Seed = true
	cfg.UploadRateLimiter = e.limiter
	cfg.HTTPProxy = proxy.Func
	if configure != nil {
		configure(cfg)
	}
	// anacrolix/torrent's tracker announcer does not stop on Client.Close and can
	// keep dispatching announces for a dropped torrent until it is garbage-collected.
	baseDirector := cfg.HttpRequestDirector
	cfg.HttpRequestDirector = func(req *http.Request) error {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if baseDirector != nil {
			return baseDirector(req)
		}
		return nil
	}
	e.client, err = torrent.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("start BitTorrent client: %w", err)
	}
	if !config.DeferRestore {
		for _, task := range e.orderedTasksLocked() {
			if task.Policy.Paused || task.Policy.ManuallyStopped || task.Policy.AutoStopped {
				continue
			}
			if startErr := e.startLocked(task, e.ctx); startErr != nil {
				task.err = startErr
			}
		}
	}
	e.scheduleLocked(false)
	go e.run()
	return e, nil
}

// Ensure is idempotent. Existing tasks retain their user intent; Resume explicitly changes it.
// Context cancels admission/metainfo fetching, not the lifetime of an admitted download.
func (e *Engine) Ensure(task Task) error {
	ctx := task.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(task.ID) == "" || strings.TrimSpace(task.Folder) == "" {
		return errors.New("task ID and content folder are required")
	}
	if task.Magnet != "" {
		spec, err := sourceSpec(ctx, Task{Magnet: task.Magnet})
		if err != nil {
			return err
		}
		if err := validateIdentity(task.ID, spec); err != nil {
			return err
		}
	}
	folder, err := filepath.Abs(task.Folder)
	if err != nil {
		return err
	}
	cleanFolder := filepath.Clean(folder)
	task.Folder, task.Context = cleanFolder, nil
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return ErrClosed
	}
	if removal := e.removals[task.ID]; removal != nil {
		if err := e.cleanupLocked(removal); err != nil {
			e.mu.Unlock()
			return fmt.Errorf("finish earlier removal: %w", err)
		}
	}
	// Fast path: a confirmed replay keeps its intent without calling EvalSymlinks
	// or resolving the source again. A mismatch may just be an unresolved alias
	// of the stored folder, so it checks canonicalPath before falling through.
	if existing := e.tasks[task.ID]; existing != nil {
		if sameTask(existing.Task, task) == nil {
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()
		if canonical, canonicalErr := canonicalPath(cleanFolder); canonicalErr == nil {
			task.Folder = filepath.Clean(canonical)
		}
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			return ErrClosed
		}
		if existing := e.tasks[task.ID]; existing != nil && sameTask(existing.Task, task) == nil {
			e.mu.Unlock()
			return nil
		}
	}
	e.mu.Unlock()

	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(e.ctx, cancel)
	defer func() { stop(); cancel() }()
	spec, err := sourceSpecWithClient(requestCtx, e.httpClient, task)
	task.Prefetched = nil
	if err != nil {
		return err
	}
	if err = requestCtx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if err := requestCtx.Err(); err != nil {
		return err
	}
	// Canonicalize before the replay check: a first admission stores the
	// folder resolved, while a racing or restarted replay may still carry the
	// unresolved alias, and sameTask compares path strings.
	if err = os.MkdirAll(task.Folder, 0o755); err != nil {
		return fmt.Errorf("create content folder: %w", err)
	}
	canonical, err := canonicalPath(task.Folder)
	if err != nil {
		return fmt.Errorf("resolve content folder %q: %w", task.Folder, err)
	}
	task.Folder = canonical
	if existing := e.tasks[task.ID]; existing != nil {
		return sameTask(existing.Task, task)
	}
	for _, other := range e.tasks {
		if foldersConflict(other.Task, task) {
			return fmt.Errorf("folder overlaps task %q", other.ID)
		}
	}
	if overlappingFolders(e.dir, task.Folder) {
		return errors.New("content folder must be isolated from engine state")
	}
	for _, removal := range e.removals {
		if foldersConflict(removal.Task, task) {
			return errors.New("content folder has unfinished cleanup")
		}
	}
	j := &entry{savedTask: savedTask{Task: task}}
	if err = e.addLocked(j, spec, false); err != nil {
		return err
	}
	if err := requestCtx.Err(); err != nil {
		_ = e.detachLocked(j)
		return err
	}
	e.tasks[j.ID] = j
	if j.InfoHash != "" && e.tasksByHash != nil {
		e.tasksByHash[j.InfoHash] = j
	}
	e.enqueueLocked(j)
	if err = e.saveLocked(); err != nil {
		delete(e.tasks, j.ID)
		if j.InfoHash != "" && e.tasksByHash != nil && e.tasksByHash[j.InfoHash] == j {
			delete(e.tasksByHash, j.InfoHash)
		}
		_ = e.detachLocked(j)
		return err
	}
	e.scheduleLocked(false)
	return nil
}

func sameTask(a, b Task) error {
	if !samePath(a.Folder, b.Folder) || a.Shared != b.Shared {
		return errors.New("task ID already belongs to a different folder")
	}
	return nil
}

// PrefetchTorrent fetches raw HTTP torrent metadata outside the engine lock when
// the task is not yet admitted, letting callers overlap bounded metadata reads
// before sequential admission.
func (e *Engine) PrefetchTorrent(ctx context.Context, task Task) ([]byte, error) {
	if (task.Prefetched != nil && len(task.Prefetched.Data) > 0) || task.TorrentURL == "" {
		if task.Prefetched != nil {
			return task.Prefetched.Data, nil
		}
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(task.ID)
	if id == "" || strings.TrimSpace(task.Folder) == "" {
		return nil, nil
	}
	if task.Magnet != "" {
		spec, err := sourceSpec(ctx, Task{Magnet: task.Magnet})
		if err != nil || validateIdentity(id, spec) != nil {
			return nil, nil
		}
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, ErrClosed
	}
	if e.tasks[id] != nil {
		e.mu.Unlock()
		return nil, nil
	}
	e.mu.Unlock()

	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(e.ctx, cancel)
	defer func() { stop(); cancel() }()
	return fetchTorrentBytesWithClient(requestCtx, e.httpClient, task.TorrentURL)
}

func sourceSpec(ctx context.Context, task Task) (*torrent.TorrentSpec, error) {
	return sourceSpecWithClient(ctx, torrentHTTPClient, task)
}

func sourceSpecWithClient(ctx context.Context, client *http.Client, task Task) (*torrent.TorrentSpec, error) {
	var magnet *torrent.TorrentSpec
	if task.Magnet != "" {
		spec, err := torrent.TorrentSpecFromMagnetUri(task.Magnet)
		if err != nil {
			return nil, fmt.Errorf("invalid magnet: %w", err)
		}
		if spec.InfoHash == (metainfo.Hash{}) {
			return nil, errors.New("magnet requires a v1 BT info hash")
		}
		magnet = spec
		if task.Prefetched == nil && task.TorrentURL == "" {
			return spec, nil
		}
	}
	var (
		spec *torrent.TorrentSpec
		err  error
	)
	switch {
	case task.Prefetched != nil && len(task.Prefetched.Data) > 0:
		spec, err = decodeSpec(task.Prefetched.Data)
	case task.Prefetched != nil && task.Prefetched.Err != nil:
		err = task.Prefetched.Err
	default:
		spec, err = fetchTorrentSpecWithClient(ctx, client, task.TorrentURL)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if magnet != nil {
			return magnet, nil
		}
		return nil, err
	}
	if magnet != nil {
		if magnet.InfoHash != spec.InfoHash {
			return nil, errors.New("torrent metadata does not match magnet info hash")
		}
		spec.PeerAddrs = append(spec.PeerAddrs, magnet.PeerAddrs...)
		spec.Trackers = append(spec.Trackers, magnet.Trackers...)
	}
	return spec, nil
}

func fetchTorrentSpec(ctx context.Context, source string) (*torrent.TorrentSpec, error) {
	return fetchTorrentSpecWithClient(ctx, torrentHTTPClient, source)
}

func fetchTorrentBytesWithClient(ctx context.Context, client *http.Client, source string) ([]byte, error) {
	u, err := url.Parse(source)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, errors.New("an HTTP(S) torrent URL or magnet is required")
	}
	if client == nil {
		client = torrentHTTPClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Dipper/1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch torrent: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("torrent source returned HTTP %d", resp.StatusCode)
	}
	const maxMetainfo = 16 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxMetainfo+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxMetainfo {
		return nil, errors.New("torrent metadata exceeds 16 MiB")
	}
	return b, nil
}

func fetchTorrentSpecWithClient(ctx context.Context, client *http.Client, source string) (*torrent.TorrentSpec, error) {
	b, err := fetchTorrentBytesWithClient(ctx, client, source)
	if err != nil {
		return nil, err
	}
	return decodeSpec(b)
}

func decodeSpec(b []byte) (*torrent.TorrentSpec, error) {
	mi, err := metainfo.Load(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("invalid torrent metadata: %w", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err == nil && spec.InfoHash == (metainfo.Hash{}) {
		err = errors.New("torrent requires a v1 BT info hash")
	}
	return spec, err
}

func (e *Engine) metadataPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(e.dir, hex.EncodeToString(sum[:])+".torrent")
}

func (e *Engine) startLocked(j *entry, ctx context.Context) error {
	spec, cachedTrackers, candidate, err := e.prepareStart(j.savedTask, ctx)
	if err != nil {
		return err
	}
	return e.addLocked(j, spec, e.cachedStartTrackersLocked(j.savedTask, spec, cachedTrackers, candidate))
}

func (e *Engine) prepareStart(saved savedTask, ctx context.Context) (*torrent.TorrentSpec, [][]string, bool, error) {
	if err := checkSavedFolder(saved.Folder); err != nil {
		return nil, nil, false, err
	}
	if err := os.MkdirAll(saved.Folder, 0o755); err != nil {
		return nil, nil, false, err
	}
	b, err := os.ReadFile(e.metadataPath(saved.ID))
	var spec *torrent.TorrentSpec
	loadedFromCache := false
	var cachedTrackers [][]string
	if err == nil {
		spec, err = decodeSpec(b)
		if err == nil {
			loadedFromCache = true
			cachedTrackers = spec.Trackers
			previous := trackerTiers{user: saved.AppliedExtra, remote: saved.AppliedRemote, legacyBuiltin: saved.AppliedBuiltin}
			spec.Trackers, _ = reconciledTiers(spec.Trackers, previous, trackerTiers{}, nil)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		spec, err = sourceSpecWithClient(ctx, e.httpClient, saved.Task)
	}
	if err != nil {
		return nil, nil, false, err
	}
	magnetAddedTrackers := false
	if saved.Magnet != "" {
		magnet, parseErr := sourceSpec(ctx, Task{Magnet: saved.Magnet})
		if parseErr != nil {
			return nil, nil, false, parseErr
		}
		if len(spec.InfoBytes) > 0 && (magnet.InfoHash != (metainfo.Hash{}) && magnet.InfoHash != spec.InfoHash || magnet.InfoHashV2.Ok && magnet.InfoHashV2 != spec.InfoHashV2) {
			return nil, nil, false, errors.New("cached metadata does not match magnet")
		}
		spec.PeerAddrs = append(spec.PeerAddrs, magnet.PeerAddrs...)
		if len(magnet.Trackers) > 0 {
			magnetAddedTrackers = true
			spec.Trackers = append(spec.Trackers, magnet.Trackers...)
		}
	}
	candidate := loadedFromCache && !magnetAddedTrackers && len(saved.AppliedBuiltin) == 0 && len(spec.InfoBytes) > 0
	return spec, cachedTrackers, candidate, nil
}

func (e *Engine) cachedStartTrackersLocked(saved savedTask, spec *torrent.TorrentSpec, cachedTrackers [][]string, candidate bool) bool {
	if !candidate {
		return false
	}
	nextTiers, nextInjected := e.trackerTiersLocked(spec.Trackers, trackerTiers{})
	return slices.Equal(saved.AppliedExtra, nextInjected.user) &&
		slices.Equal(saved.AppliedRemote, nextInjected.remote) &&
		sameTrackerTiers(cachedTrackers, nextTiers)
}

func sameTrackerTiers(a, b [][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !slices.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func (e *Engine) addLocked(j *entry, spec *torrent.TorrentSpec, metadataAlreadySaved bool) error {
	if err := validateIdentity(j.ID, spec); err != nil {
		return err
	}
	tiers, injected := e.trackerTiersLocked(spec.Trackers, trackerTiers{})
	spec.Trackers = tiers
	if spec.InfoHash != (metainfo.Hash{}) {
		hexHash := spec.InfoHash.HexString()
		if e.tasksByHash != nil {
			if other := e.tasksByHash[hexHash]; other != nil && other != j {
				return fmt.Errorf("content already belongs to task %q", other.ID)
			}
		} else {
			for _, other := range e.tasks {
				if other != j && other.InfoHash == hexHash {
					return fmt.Errorf("content already belongs to task %q", other.ID)
				}
			}
		}
	}
	j.failure.Store(nil)
	epoch := j.generation.Add(1)
	store := &diskStorage{
		folder: j.Folder, completion: e.completion, failure: &j.failure, task: j.Task,
		ownership: e.ownership, now: e.engineNow, handleBudget: &e.handleBudget,
	}
	spec.Storage = store
	spec.DisallowDataDownload, spec.DisallowDataUpload = true, true
	spec.IgnoreUnverifiedPieceCompletion = true
	t, added, err := e.client.AddTorrentSpec(spec)
	if err != nil {
		_ = store.close()
		return fmt.Errorf("add torrent: %w", err)
	}
	if !added {
		_ = store.close()
		return errors.New("torrent is already attached to another task")
	}
	if failure := j.failure.Load(); failure != nil {
		t.Drop()
		_ = store.close()
		return failure.err
	}
	j.torrent, j.storage, j.err, j.requested, j.hasInfo = t, store, nil, false, false
	if t.Info() != nil {
		j.Name, j.TotalBytes, j.hasInfo = t.Name(), t.Length(), true
	}
	j.metadataSaved = metadataAlreadySaved && t.Info() != nil
	j.appliedTrackers = injected
	oldHash := j.InfoHash
	j.InfoHash = t.InfoHash().HexString()
	if e.active != nil {
		e.active[j.ID] = j
	}
	j.Complete = false
	j.previous = observation{at: e.now(), awake: e.awake()}
	t.SetOnWriteChunkError(func(err error) {
		if j.generation.Load() == epoch {
			j.failure.Store(&taskFailure{err})
		}
	})
	if err = e.saveMetadataLocked(j); err != nil {
		t.Drop()
		_ = store.close()
		j.torrent, j.storage = nil, nil
		if e.active != nil {
			delete(e.active, j.ID)
		}
		return err
	}
	if e.tasksByHash != nil && e.tasks[j.ID] == j {
		if oldHash != "" && oldHash != j.InfoHash && e.tasksByHash[oldHash] == j {
			delete(e.tasksByHash, oldHash)
		}
		if j.InfoHash != "" {
			e.tasksByHash[j.InfoHash] = j
		}
	}
	return nil
}

func validateIdentity(id string, spec *torrent.TorrentSpec) error {
	if len(id) != 40 {
		return nil
	}
	expected, err := hex.DecodeString(id)
	if err != nil {
		return errors.New("task identity must be a hexadecimal info hash")
	}
	actual := spec.InfoHash
	if actual == (metainfo.Hash{}) && spec.InfoHashV2.Ok {
		actual = *spec.InfoHashV2.Value.ToShort()
	}
	if !bytes.Equal(expected, actual[:]) {
		return fmt.Errorf("task info hash %s does not match source %s", id, actual.HexString())
	}
	return nil
}

func (e *Engine) saveMetadataLocked(j *entry) error {
	if j.torrent == nil || j.torrent.Info() == nil || j.metadataSaved {
		return nil
	}
	mi := j.torrent.Metainfo()
	var b bytes.Buffer
	if err := mi.Write(&b); err != nil {
		return err
	}
	if err := atomicWrite(e.metadataPath(j.ID), b.Bytes()); err != nil {
		return fmt.Errorf("save torrent metadata: %w", err)
	}
	j.metadataSaved = true
	j.AppliedExtra, j.AppliedRemote, j.AppliedBuiltin = j.appliedTrackers.user, j.appliedTrackers.remote, nil
	return nil
}

func (e *Engine) Pause(id string) error  { return e.changeIntent(id, "pause") }
func (e *Engine) Resume(id string) error { return e.changeIntent(id, "resume") }

// DeleteUnownedConflict deletes the confirmed file of a blocked, unadmitted task.
func (e *Engine) DeleteUnownedConflict(id, folder, confirmedFolder, path string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if e.tasks[id] != nil || e.removals[id] != nil {
		return errors.New("download task has changed")
	}
	if err := e.checkConflictFolderLocked(id, folder, confirmedFolder); err != nil {
		return err
	}
	return e.ownership.deleteUnownedFile(confirmedFolder, path)
}

func (e *Engine) checkConflictFolderLocked(id, folder, confirmedFolder string) error {
	if !filepath.IsAbs(folder) || !filepath.IsAbs(confirmedFolder) {
		return errors.New("invalid conflict folder")
	}
	canonical, err := resolveConflictFolder(folder)
	if err != nil || !samePath(canonical, confirmedFolder) {
		return errors.New("download file conflict folder has changed")
	}
	folder = confirmedFolder
	stateFolder, err := resolveConflictFolder(e.dir)
	if err != nil || overlappingFolders(stateFolder, folder) {
		return errors.New("invalid conflict folder")
	}
	task := Task{ID: id, Folder: folder, Shared: true}
	resolvedFolders := make(map[string]string, len(e.tasks)+len(e.removals))
	resolveCached := func(raw string) (string, error) {
		if resolved, ok := resolvedFolders[raw]; ok {
			return resolved, nil
		}
		resolved, err := resolveConflictFolder(raw)
		if err != nil {
			return "", err
		}
		resolvedFolders[raw] = resolved
		return resolved, nil
	}
	for _, other := range e.tasks {
		if other.ID == id {
			continue
		}
		otherTask := other.Task
		otherTask.Folder, err = resolveCached(otherTask.Folder)
		if err != nil || foldersConflict(otherTask, task) {
			return errors.New("conflict folder overlaps another download task")
		}
	}
	for _, removal := range e.removals {
		removalTask := removal.Task
		removalTask.Folder, err = resolveCached(removalTask.Folder)
		if err != nil || foldersConflict(removalTask, task) {
			return errors.New("conflict folder has unfinished cleanup")
		}
	}
	return nil
}

// DeleteUnownedConflictAndResume handles a conflict discovered after magnet admission.
func (e *Engine) DeleteUnownedConflictAndResume(id, folder, path string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	j := e.tasks[id]
	if j == nil {
		return ErrNotFound
	}
	var conflict *FileConflictError
	if !errors.As(j.err, &conflict) || !conflict.Unowned() || conflict.Path != path || !j.Shared || !samePath(conflict.Folder, folder) {
		return errors.New("download file conflict has changed")
	}
	if err := e.checkConflictFolderLocked(id, j.Folder, folder); err != nil {
		return err
	}
	if err := e.detachLocked(j); err != nil {
		return err
	}
	if err := e.ownership.deleteUnownedFile(folder, path); err != nil {
		return err
	}
	return e.changeIntentLocked(j, "resume")
}

// Stop halts a task's payload and seeding for good. Resume is the only way it
// moves again, and a mid-download stop keeps the pieces it verified, so a
// later resume continues instead of starting over.
func (e *Engine) Stop(id string) error { return e.changeIntent(id, "stop") }

func (e *Engine) changeIntent(id, action string) error {
	if action == "resume" {
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			return ErrClosed
		}
		j := e.tasks[id]
		if j == nil {
			e.mu.Unlock()
			return ErrNotFound
		}
		e.sampleLocked(j, e.now(), e.awake(), e.isOnlineLocked())
		old, oldOrder := j.Policy, j.queueOrder
		if old.Paused || old.ManuallyStopped || j.err != nil {
			e.enqueueLocked(j)
		}
		j.Policy.Paused, j.Policy.ManuallyStopped = false, false
		if err := e.saveLocked(); err != nil {
			j.Policy, j.queueOrder = old, oldOrder
			e.mu.Unlock()
			return err
		}
		j.err = nil
		e.scheduleLocked(false)
		e.mu.Unlock()
		return e.startTask(id)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	j := e.tasks[id]
	if j == nil {
		return ErrNotFound
	}
	return e.changeIntentLocked(j, action)
}

func (e *Engine) changeIntentLocked(j *entry, action string) error {
	e.sampleLocked(j, e.now(), e.awake(), e.isOnlineLocked())
	defer e.scheduleLocked(false)
	old, oldOrder := j.Policy, j.queueOrder
	switch action {
	case "pause":
		e.cancelStartLocked(j)
		j.Policy.Paused = true
	case "stop":
		e.cancelStartLocked(j)
		j.Policy.ManuallyStopped = true
	case "resume":
		if old.Paused || old.ManuallyStopped || j.err != nil {
			e.enqueueLocked(j)
		}
		j.Policy.Paused, j.Policy.ManuallyStopped = false, false
	}
	if err := e.saveLocked(); err != nil {
		j.Policy, j.queueOrder = old, oldOrder
		return err
	}
	if action != "resume" {
		beforeDetach := j.savedTask
		detachErr := e.detachLocked(j)
		var saveErr error
		if !sameSavedTaskCore(&beforeDetach, &j.savedTask) || !sameSavedTaskCounters(&beforeDetach, &j.savedTask) {
			saveErr = e.saveLocked()
		}
		return errors.Join(detachErr, saveErr)
	}
	j.err = nil
	if j.torrent == nil && !j.Policy.AutoStopped {
		if err := e.startLocked(j, e.ctx); err != nil {
			j.err = err
			return err
		}
	}
	return nil
}

func (e *Engine) detachLocked(j *entry) error {
	if e.active != nil {
		delete(e.active, j.ID)
	}
	if j.torrent == nil {
		if j.storage != nil {
			err := j.storage.close()
			j.storage = nil
			return err
		}
		return nil
	}
	metaErr := e.saveMetadataLocked(j)
	j.torrent.Drop()
	var closeErr error
	if j.storage != nil {
		closeErr = j.storage.close()
		j.storage = nil
	}
	stats := j.torrent.Stats()
	j.Policy.UploadedBytes += counterDelta(j.previous.up, stats.BytesWrittenData.Int64())
	j.Policy.DownloadedBytes += counterDelta(j.previous.down, stats.BytesReadData.Int64())
	j.torrent = nil
	j.hasInfo = false
	j.transfer, j.idleDownload = transferWaiting, 0
	j.previous = observation{}
	j.upSpeed, j.downSpeed = 0, 0
	return errors.Join(metaErr, closeErr)
}

// Remove forgets a task: the torrent is dropped, the task leaves the durable
// checkpoint, and its owned files and saved metadata are deleted. The
// checkpoint is rewritten before the files go, so a crash mid-removal cannot
// resurrect a task whose folder is already gone. A failure deleting the files
// leaves them on disk as orphans and is reported; submitting the same hash
// again re-verifies and reuses what survived.
func (e *Engine) Remove(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	j := e.tasks[id]
	if j == nil {
		if removal := e.removals[id]; removal != nil {
			if err := e.cleanupLocked(removal); err != nil {
				return errors.Join(ErrRemoveCleanup, err)
			}
			return nil
		}
		return ErrNotFound
	}
	e.cancelStartLocked(j)
	detachErr := e.detachLocked(j)
	defer e.scheduleLocked(false)
	if err := e.restoreClaim(j); err != nil && !ignorableRestoreClaim(j, err) {
		j.err = errors.Join(detachErr, err)
		return j.err
	}
	delete(e.tasks, id)
	if j.InfoHash != "" && e.tasksByHash != nil && e.tasksByHash[j.InfoHash] == j {
		delete(e.tasksByHash, j.InfoHash)
	}
	e.removals[id] = j
	if err := e.saveLocked(); err != nil {
		delete(e.removals, id)
		e.tasks[id] = j
		if j.InfoHash != "" && e.tasksByHash != nil {
			e.tasksByHash[j.InfoHash] = j
		}
		j.err = errors.Join(detachErr, err)
		return j.err
	}
	if err := errors.Join(detachErr, e.cleanupLocked(j)); err != nil {
		return errors.Join(ErrRemoveCleanup, err)
	}
	return nil
}

func (e *Engine) cleanupLocked(j *entry) error {
	if err := e.ownership.remove(j.Task); err != nil {
		return err
	}
	if err := os.Remove(e.metadataPath(j.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := e.ownership.release(j.ID); err != nil {
		return err
	}
	if !j.Shared {
		if err := os.Remove(j.Folder); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	delete(e.removals, j.ID)
	if err := e.saveLocked(); err != nil {
		e.removals[j.ID] = j
		return err
	}
	return nil
}

func (e *Engine) restoreClaim(j *entry) error {
	_, err := e.restoreClaimInternal(j, false)
	return err
}

func (e *Engine) restoreClaimBatched(j *entry) (bool, error) {
	return e.restoreClaimInternal(j, true)
}

func (e *Engine) restoreClaimInternal(j *entry, deferSave bool) (bool, error) {
	if err := e.ownership.checkClaim(j.Task); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	b, err := os.ReadFile(e.metadataPath(j.ID))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		if !j.Shared {
			return false, fmt.Errorf("%w: %v", errLegacyMetadataUnreadable, err)
		}
		return false, err
	}
	spec, err := decodeSpec(b)
	if err != nil {
		return false, err
	}
	if err := validateIdentity(j.ID, spec); err != nil {
		return false, err
	}
	if j.Shared {
		return false, errors.New("shared task metadata has no durable file ownership")
	}
	var info metainfo.Info
	if err := bencode.Unmarshal(spec.InfoBytes, &info); err != nil {
		return false, err
	}
	files, err := torrentFiles(&info)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(j.Folder, 0o755); err != nil {
		return false, err
	}
	e.ownership.mu.Lock()
	defer e.ownership.mu.Unlock()
	root, err := checkedRoot(j.Task.Folder)
	if err != nil {
		return false, err
	}
	defer root.Close()
	_, existed := e.ownership.claims[j.Task.ID]
	_, err = e.ownership.reserveWithRoot(root, make(dirNameCache), j.Task, spec.InfoHash.HexString(), files, deferSave)
	return !existed && err == nil, err
}

var errLegacyMetadataUnreadable = errors.New("legacy task metadata is unreadable")

func ignorableRestoreClaim(j *entry, err error) bool {
	return j != nil && !j.Shared && errors.Is(err, errLegacyMetadataUnreadable)
}

func uploadRate(bytes int64) rate.Limit {
	if bytes < 0 {
		return rate.Inf
	}
	return rate.Limit(bytes)
}

// SetUploadLimit changes the one shared client budget. Zero blocks payload upload; negative is unlimited.
func (e *Engine) SetUploadLimit(bytes int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	e.limiter.SetLimit(uploadRate(bytes))
	return nil
}

// SetSeedTarget changes the seeding-time stop target for running and future
// tasks. A non-positive duration restores the default one hour; -1 seeds
// without a time limit. Seeding time already accumulated is not reset.
func (e *Engine) SetSeedTarget(target time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seedTarget = target
	for _, j := range e.tasks {
		j.Policy.SeedTarget = target
	}
}

// SetRatioTarget changes the share-ratio stop target for running and future
// tasks; -1 stops only on seeding time.
func (e *Engine) SetRatioTarget(target float64) {
	if target != seedRatioUnlimited && target <= 0 {
		target = 1
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ratioTarget = target
	for _, j := range e.tasks {
		j.Policy.RatioTarget = target
	}
}

func (e *Engine) SetTrackerSettings(extra, disabled []string) {
	normExtra := normalizeTrackers(extra)
	normDisabled := normalizeTrackers(disabled)
	e.mu.Lock()
	defer e.mu.Unlock()
	if slices.Equal(e.extraTrackers, normExtra) && slices.Equal(e.disabledTrackers, normDisabled) {
		return
	}
	e.extraTrackers = normExtra
	e.disabledTrackers = normDisabled
	e.updateTrackersLocked()
}

func (e *Engine) trackerTiersLocked(current [][]string, previous trackerTiers) ([][]string, trackerTiers) {
	configured := trackerTiers{user: e.extraTrackers, remote: e.remoteTrackers}
	return reconciledTiers(current, previous, configured, e.disabledTrackers)
}

func (e *Engine) updateTrackersLocked() {
	source := e.tasks
	if e.active != nil {
		source = e.active
	}
	for _, j := range source {
		if j.torrent == nil {
			continue
		}
		current := j.torrent.Metainfo().AnnounceList
		tiers, injected := e.trackerTiersLocked(current, j.appliedTrackers)
		if sameTrackerTiers(current, tiers) &&
			slices.Equal(j.appliedTrackers.user, injected.user) &&
			slices.Equal(j.appliedTrackers.remote, injected.remote) &&
			len(j.appliedTrackers.legacyBuiltin) == 0 {
			continue
		}
		j.torrent.ModifyTrackers(tiers)
		j.appliedTrackers = injected
		j.metadataSaved = false
	}
}

// SetNetworkAvailable overrides automatic detection until the engine is closed.
// The core can provide authoritative OS network-change events, including on non-Windows hosts.
func (e *Engine) SetNetworkAvailable(available bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.network = &available
	source := e.tasks
	if e.active != nil {
		source = e.active
	}
	for _, j := range source {
		j.previous.eligible = false
		j.previous.downloadEligible = false
	}
}

// SetRemoteTrackers replaces the automatically refreshed tracker tier and
// announces new URLs to running tasks; every admission also merges the tier
// into the spec.
func (e *Engine) SetRemoteTrackers(trackers []string) {
	norm := normalizeTrackers(trackers)
	e.mu.Lock()
	defer e.mu.Unlock()
	if slices.Equal(e.remoteTrackers, norm) {
		return
	}
	e.remoteTrackers = norm
	e.updateTrackersLocked()
}

func (e *Engine) SetSuspended(suspended bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.suspended = suspended
	source := e.tasks
	if e.active != nil {
		source = e.active
	}
	for _, j := range source {
		j.previous.eligible = false
		j.previous.downloadEligible = false
	}
}

func (e *Engine) isOnlineLocked() bool {
	if e.suspended {
		return false
	}
	if e.network != nil {
		return *e.network
	}
	return e.online()
}

func (e *Engine) run() {
	defer close(e.done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			e.runSampleTick()
		}
	}
}

func (e *Engine) runSampleTick() {
	var (
		snap      checkpoint
		dir       string
		seq       uint64
		now       time.Time
		needWrite bool
		storages  []*diskStorage
	)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	awakeFn, onlineFn := e.awake, e.online
	suspended := e.suspended
	netOverride := e.network
	hasActive := e.active == nil || len(e.active) > 0
	e.mu.Unlock()

	var awake time.Duration
	var online bool
	if hasActive {
		if awakeFn != nil {
			awake = awakeFn()
		}
		if suspended {
			online = false
		} else if netOverride != nil {
			online = *netOverride
		} else if onlineFn != nil {
			online = onlineFn()
		}
	}

	e.mu.Lock()
	if !e.closed {
		now = e.engineNow()
		if e.suspended {
			online = false
		} else if e.network != nil {
			online = *e.network
		}
		source := e.tasks
		if e.active != nil {
			source = e.active
		}
		for _, j := range source {
			e.sampleLocked(j, now, awake, online)
		}
		e.scheduleLocked(online)
		for _, j := range source {
			if j.storage != nil {
				storages = append(storages, j.storage)
			}
		}
		if e.needsPeriodicCheckpointLocked(now) {
			snap = e.buildCheckpointLocked()
			dir = e.dir
			e.checkpointSeq++
			seq = e.checkpointSeq
			needWrite = true
		}
	}
	e.mu.Unlock()
	for _, s := range storages {
		s.evictIdle(now)
	}
	if !needWrite {
		return
	}
	written, err := e.writeCheckpoint(dir, snap, seq)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || seq <= e.savedCheckpointSeq {
		return
	}
	if err != nil {
		e.checkpointErr = err
		return
	}
	if written {
		e.savedCheckpoint = snap
		e.savedCheckpointSeq = seq
		e.lastCheckpointAt = now
		e.checkpointErr = nil
	}
}

func (e *Engine) sampleLocked(j *entry, now time.Time, awake time.Duration, online bool) {
	if j.torrent == nil {
		return
	}
	t := j.torrent
	previousBytes := j.CompletedBytes
	if failure := j.failure.Load(); failure != nil {
		j.err = failure.err
	}
	if err := e.saveMetadataLocked(j); err != nil {
		j.err = err
	}
	if t.Info() != nil {
		if !j.hasInfo {
			j.Name, j.TotalBytes = t.Name(), t.Length()
			j.hasInfo = true
		}
		j.CompletedBytes = t.BytesCompleted()
		j.Complete = t.Complete().Bool()
	}
	var up, down int64
	if j.transfer != transferWaiting {
		stats := t.Stats()
		up, down = stats.BytesWrittenData.Int64(), stats.BytesReadData.Int64()
	} else {
		up, down = j.previous.up, j.previous.down
	}
	cur := observation{at: now, awake: awake, up: up, down: down}
	cur.eligible = j.Complete && online && !e.suspended && !j.Policy.Paused && !j.Policy.ManuallyStopped && !j.Policy.AutoStopped && j.err == nil
	cur.downloadEligible = j.transfer == transferDownloading && !j.Complete && online && !e.suspended
	if j.CompletedBytes > previousBytes || counterDelta(j.previous.down, cur.down) > 0 {
		j.idleDownload = 0
	} else if j.previous.downloadEligible && cur.downloadEligible {
		j.idleDownload += observedTime(j.previous, cur)
	}
	j.Policy.SeedTarget = e.seedTarget
	j.Policy.RatioTarget = e.ratioTarget
	j.Policy.observe(j.previous, cur, j.Complete, j.TotalBytes)
	if dt := now.Sub(j.previous.at).Seconds(); dt > 0 && j.transfer != transferWaiting {
		j.downSpeed = int64(float64(counterDelta(j.previous.down, cur.down)) / dt)
		j.upSpeed = int64(float64(counterDelta(j.previous.up, cur.up)) / dt)
	}
	j.previous = cur
	if j.err != nil || j.Policy.AutoStopped {
		if err := e.detachLocked(j); err != nil {
			j.err = err
		}
	}
}

// PlayableFiles lists the files of a finished task that can be opened by the
// system player. A task must have downloaded its whole content: files on disk
// are never the source of truth, a task that has not finished has none, and a
// partial file is not offered. The returned paths are absolute and sorted by
// their path inside the torrent, so an episode pack opens in release order.
func (e *Engine) PlayableFiles(id string) ([]string, error) {
	files, err := e.downloadFiles(id)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return paths, nil
}

// PlayableFilesBatch resolves independent tasks in one call, sharing path checks
// for tasks in the same folder. Results and errors correspond to ids by index.
func (e *Engine) PlayableFilesBatch(ids []string) ([][]string, []error) {
	files, errs := e.downloadFilesBatch(ids)
	paths := make([][]string, len(ids))
	for i, taskFiles := range files {
		if errs[i] != nil {
			continue
		}
		paths[i] = make([]string, 0, len(taskFiles))
		for _, file := range taskFiles {
			paths[i] = append(paths[i], file.Path)
		}
	}
	return paths, errs
}

// DownloadFiles lists the files of a finished task with their on-disk sizes,
// so the UI can show what an episode pack contains. Files on disk are never
// the source of truth: an unfinished task has none, and a partial file is
// not offered.
func (e *Engine) DownloadFiles(id string) ([]DownloadedFile, error) {
	return e.downloadFiles(id)
}

func (e *Engine) downloadFiles(id string) ([]DownloadedFile, error) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, ErrClosed
	}
	j := e.tasks[id]
	if j == nil {
		e.mu.Unlock()
		return nil, ErrNotFound
	}
	if !j.Complete {
		e.mu.Unlock()
		return nil, nil
	}
	task := j.Task
	store := j.storage
	hasTorrent := j.torrent != nil
	var verified map[string]bool
	if j.torrent != nil && j.torrent.Info() != nil {
		tFiles := j.torrent.Files()
		verified = make(map[string]bool, len(tFiles))
		for _, file := range tFiles {
			verified[filepath.Clean(filepath.FromSlash(file.Path()))] = file.BytesCompleted() >= file.Length()
		}
	}
	e.mu.Unlock()

	if store != nil {
		_ = store.releaseWriters()
	}
	files, err := e.ownership.files(task)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return []DownloadedFile{}, nil
	}
	root, err := checkedRoot(task.Folder)
	if err != nil {
		return []DownloadedFile{}, nil
	}
	defer root.Close()
	cache := make(dirNameCache)
	result := make([]DownloadedFile, 0, len(files))
	for _, f := range files {
		if hasTorrent && !verified[f.Path] {
			continue
		}
		if path, size, ok := existingFileWithSizeCached(root, task.Folder, f.Path, cache); ok && size == f.Length {
			result = append(result, DownloadedFile{Path: path, Size: size})
		}
	}
	sortDownloadedFiles(result)
	return result, nil
}

type playableBatchTask struct {
	task       Task
	store      *diskStorage
	hasTorrent bool
	verified   map[string]bool
	complete   bool
}

func (e *Engine) downloadFilesBatch(ids []string) ([][]DownloadedFile, []error) {
	results := make([][]DownloadedFile, len(ids))
	errs := make([]error, len(ids))
	jobs := make([]playableBatchTask, len(ids))
	e.mu.Lock()
	for i, id := range ids {
		if e.closed {
			errs[i] = ErrClosed
			continue
		}
		j := e.tasks[id]
		if j == nil {
			errs[i] = ErrNotFound
			continue
		}
		if !j.Complete {
			continue
		}
		job := playableBatchTask{task: j.Task, store: j.storage, hasTorrent: j.torrent != nil, complete: true}
		if j.torrent != nil && j.torrent.Info() != nil {
			tFiles := j.torrent.Files()
			job.verified = make(map[string]bool, len(tFiles))
			for _, file := range tFiles {
				job.verified[filepath.Clean(filepath.FromSlash(file.Path()))] = file.BytesCompleted() >= file.Length()
			}
		}
		jobs[i] = job
	}
	e.mu.Unlock()

	groups := make(map[string][]int)
	var folders []string
	for i, job := range jobs {
		if !job.complete {
			continue
		}
		if _, ok := groups[job.task.Folder]; !ok {
			folders = append(folders, job.task.Folder)
		}
		groups[job.task.Folder] = append(groups[job.task.Folder], i)
	}
	for _, folder := range folders {
		e.resolvePlayableFolder(folder, groups[folder], jobs, results, errs)
	}
	return results, errs
}

func (e *Engine) resolvePlayableFolder(folder string, indices []int, jobs []playableBatchTask, results [][]DownloadedFile, errs []error) {
	claims := make([][]ownedFile, len(indices))
	hasFiles := false
	for n, i := range indices {
		job := jobs[i]
		if job.store != nil {
			_ = job.store.releaseWriters()
		}
		files, err := e.ownership.files(job.task)
		if err != nil {
			errs[i] = err
			continue
		}
		claims[n] = files
		hasFiles = hasFiles || len(files) > 0
	}
	if !hasFiles {
		return
	}
	root, err := checkedRoot(folder)
	if err != nil {
		return
	}
	defer root.Close()
	cache := make(dirNameCache)
	for n, i := range indices {
		if errs[i] != nil {
			continue
		}
		job := jobs[i]
		result := make([]DownloadedFile, 0, len(claims[n]))
		for _, file := range claims[n] {
			if job.hasTorrent && !job.verified[file.Path] {
				continue
			}
			if path, size, ok := existingFileWithSizeCached(root, folder, file.Path, cache); ok && size == file.Length {
				result = append(result, DownloadedFile{Path: path, Size: size})
			}
		}
		sortDownloadedFiles(result)
		results[i] = result
	}
}

func existingFileWithSize(folder, torrentPath string) (string, int64, bool) {
	root, err := checkedRoot(folder)
	if err != nil {
		return "", 0, false
	}
	defer root.Close()
	return existingFileWithSizeCached(root, folder, torrentPath, nil)
}

func existingFileWithSizeCached(root *os.Root, folder, torrentPath string, cache dirNameCache) (string, int64, bool) {
	for _, part := range strings.Split(filepath.ToSlash(torrentPath), "/") {
		if safeComponent(part) != nil {
			return "", 0, false
		}
	}
	localPath := filepath.FromSlash(torrentPath)
	// checkPathCached verifies safety, case collisions and reparse points and
	// returns Lstat info, avoiding opening a Unix FIFO before confirming a regular file.
	stat, err := checkPathCached(root, localPath, cache)
	if err != nil || stat == nil || !stat.Mode().IsRegular() {
		return "", 0, false
	}
	file, err := root.OpenFile(localPath, os.O_RDONLY, 0)
	if err != nil {
		return "", 0, false
	}
	if err := singleLink(file); err != nil {
		file.Close()
		return "", 0, false
	}
	if err := file.Close(); err != nil {
		return "", 0, false
	}
	return filepath.Join(folder, localPath), stat.Size(), true
}

func compareASCIIFold(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca >= 0x80 || cb >= 0x80 {
				return strings.Compare(strings.ToLower(a), strings.ToLower(b))
			}
			if ca < cb {
				return -1
			}
			return 1
		}
		if ca >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func sortDownloadedFiles(files []DownloadedFile) {
	slices.SortFunc(files, func(a, b DownloadedFile) int { return compareASCIIFold(a.Path, b.Path) })
}

func (e *Engine) Snapshot() []Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snapshotLocked()
}

// SnapshotIfChanged compares against an earlier, unmodified Snapshot from this engine.
// An unchanged result returns the earlier slice. A changed result owns a new slice.
func (e *Engine) SnapshotIfChanged(previous []Snapshot) ([]Snapshot, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(previous) != len(e.tasks) {
		return e.snapshotLocked(), true
	}
	result := previous
	changed := false
	for i, old := range previous {
		j, ok := e.tasks[old.ID]
		if !ok {
			return e.snapshotLocked(), true
		}
		current := e.snapshotEntryLocked(j)
		if current == old {
			continue
		}
		if !changed {
			result = slices.Clone(previous)
			changed = true
		}
		result[i] = current
	}
	return result, changed
}

func (e *Engine) snapshotLocked() []Snapshot {
	result := make([]Snapshot, 0, len(e.tasks))
	for _, j := range e.tasks {
		result = append(result, e.snapshotEntryLocked(j))
	}
	slices.SortFunc(result, func(a, b Snapshot) int { return strings.Compare(a.ID, b.ID) })
	return result
}

func (e *Engine) snapshotEntryLocked(j *entry) Snapshot {
	s := Snapshot{ID: j.ID, Name: j.Name, InfoHash: j.InfoHash, Folder: j.Folder, TotalBytes: j.TotalBytes, CompletedBytes: j.CompletedBytes,
		DownloadedBytes: j.Policy.DownloadedBytes, UploadedBytes: j.Policy.UploadedBytes, DownloadSpeed: j.downSpeed, UploadSpeed: j.upSpeed,
		SeedingSeconds: int64(j.Policy.SeedingTime / time.Second), Complete: j.Complete, Paused: j.Policy.Paused,
		ManuallyStopped: j.Policy.ManuallyStopped, AutoStopped: j.Policy.AutoStopped}
	if s.TotalBytes > 0 {
		s.Progress = min(1, float64(s.CompletedBytes)/float64(s.TotalBytes))
	}
	s.Status = StatusMetadata
	switch {
	case j.Policy.Paused:
		s.Status = StatusPaused
	case j.Policy.ManuallyStopped:
		s.Status = StatusStopped
	case j.Policy.AutoStopped:
		s.Status = StatusCompleted
	case j.err != nil:
		s.Status = StatusError
	case j.Complete:
		s.Status = StatusSeeding
	case j.torrent != nil && j.transfer == transferWaiting:
		s.Status = StatusQueued
	case j.TotalBytes > 0:
		s.Status = StatusDownloading
	}
	if j.err != nil {
		s.Error = j.err.Error()
		var conflict *FileConflictError
		if errors.As(j.err, &conflict) {
			s.ConflictPath, s.ConflictFolder, s.UnownedFile = conflict.Path, conflict.Folder, conflict.Unowned()
		}
	}
	if e.checkpointErr != nil {
		s.Error = errors.Join(j.err, e.checkpointErr).Error()
		s.Status = StatusError
	}
	return s
}

func (e *Engine) Close() error {
	e.cancel()
	e.mu.Lock()
	if e.closed {
		err := e.closeErr
		restoreDone := e.restoreDone
		e.mu.Unlock()
		<-e.done
		if restoreDone != nil {
			<-restoreDone
		}
		return err
	}
	e.closed = true
	for _, j := range e.tasks {
		e.cancelStartLocked(j)
	}
	var errs []error
	now, awake, online := e.now(), e.awake(), e.isOnlineLocked()
	for _, j := range e.tasks {
		e.sampleLocked(j, now, awake, online)
		errs = append(errs, e.detachLocked(j))
	}
	errs = append(errs, e.client.Close()...)
	if e.httpClient != nil {
		e.httpClient.CloseIdleConnections()
	}
	errs = append(errs, e.saveLocked(), e.completion.Close())
	e.closeErr = errors.Join(errs...)
	err := e.closeErr
	e.mu.Unlock()
	<-e.done
	if e.restoreDone != nil {
		<-e.restoreDone
	}
	return err
}

func (e *Engine) load() error {
	b, err := os.ReadFile(filepath.Join(e.dir, "tasks.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var state checkpoint
	if err = json.Unmarshal(b, &state); err != nil {
		return fmt.Errorf("corrupt download checkpoint: %w", err)
	}
	if state.Version != 1 && state.Version != 2 && state.Version != 3 {
		return fmt.Errorf("unsupported download checkpoint version %d", state.Version)
	}
	type canonicalResult struct {
		path string
		err  error
	}
	canonicalCache := make(map[string]canonicalResult)
	resolveFolder := func(folder string) (string, error) {
		if res, ok := canonicalCache[folder]; ok {
			return res.path, res.err
		}
		path, err := canonicalPath(folder)
		canonicalCache[folder] = canonicalResult{path: path, err: err}
		return path, err
	}
	loadedTasks := make([]Task, 0, len(state.Tasks))
	for _, saved := range state.Tasks {
		if saved.ID == "" || !filepath.IsAbs(saved.Folder) || saved.Policy.UploadedBytes < 0 || saved.Policy.DownloadedBytes < 0 || saved.Policy.SeedingTime < 0 || e.tasks[saved.ID] != nil {
			return errors.New("invalid task in download checkpoint")
		}
		if canonical, err := resolveFolder(saved.Folder); err == nil {
			if saved.Shared && !samePath(canonical, saved.Folder) {
				return errors.New("shared content folder changed since admission")
			}
			saved.Folder = canonical
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if overlappingFolders(e.dir, saved.Folder) {
			return errors.New("checkpoint content folder overlaps state directory")
		}
		if state.Version < 3 {
			saved.AppliedBuiltin = legacyBuiltinTrackers
		}
		j := &entry{savedTask: saved}
		e.enqueueLocked(j)
		e.tasks[saved.ID] = j
		if saved.InfoHash != "" && e.tasksByHash != nil {
			e.tasksByHash[saved.InfoHash] = j
		}
		loadedTasks = append(loadedTasks, saved.Task)
	}
	if hasFolderConflict(loadedTasks) {
		return errors.New("checkpoint task folders overlap")
	}
	loadedRemovals := make([]Task, 0, len(state.Removing))
	for _, saved := range state.Removing {
		if saved.ID == "" || !filepath.IsAbs(saved.Folder) || e.tasks[saved.ID] != nil || e.removals[saved.ID] != nil || overlappingFolders(e.dir, saved.Folder) {
			return errors.New("invalid removal in download checkpoint")
		}
		e.removals[saved.ID] = &entry{savedTask: saved}
		loadedRemovals = append(loadedRemovals, saved.Task)
	}
	if len(loadedRemovals) > 0 {
		if hasFolderConflict(loadedRemovals) {
			return errors.New("checkpoint removal folders overlap")
		}
		combined := make([]Task, 0, len(loadedTasks)+len(loadedRemovals))
		combined = append(combined, loadedTasks...)
		combined = append(combined, loadedRemovals...)
		if hasFolderConflict(combined) {
			return errors.New("removal folder overlaps a checkpoint task")
		}
	}
	if state.Version == 3 && len(loadedRemovals) == 0 {
		e.savedCheckpoint = e.buildCheckpointLocked()
		e.lastCheckpointAt = e.engineNow()
	}
	return nil
}

func (e *Engine) engineNow() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

func (e *Engine) counterCheckpointInterval() time.Duration {
	if e.checkpointInterval > 0 {
		return e.checkpointInterval
	}
	return defaultCheckpointInterval
}

func (e *Engine) buildCheckpointLocked() checkpoint {
	state := checkpoint{Version: 3, Tasks: make([]savedTask, 0, len(e.tasks))}
	for _, j := range e.orderedTasksLocked() {
		task := j.savedTask
		task.Task.Context = nil
		task.AppliedExtra = slices.Clone(task.AppliedExtra)
		task.AppliedRemote = slices.Clone(task.AppliedRemote)
		task.AppliedBuiltin = slices.Clone(task.AppliedBuiltin)
		state.Tasks = append(state.Tasks, task)
	}
	for _, j := range e.removals {
		task := j.savedTask
		task.Task.Context = nil
		task.AppliedExtra = slices.Clone(task.AppliedExtra)
		task.AppliedRemote = slices.Clone(task.AppliedRemote)
		task.AppliedBuiltin = slices.Clone(task.AppliedBuiltin)
		state.Removing = append(state.Removing, task)
	}
	sort.Slice(state.Removing, func(i, j int) bool { return state.Removing[i].ID < state.Removing[j].ID })
	return state
}

func (e *Engine) writeCheckpoint(dir string, state checkpoint, seq uint64) (bool, error) {
	b, err := json.Marshal(state)
	if err != nil {
		return false, err
	}
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	if seq <= e.writtenSeq {
		return false, nil
	}
	if err = atomicWrite(filepath.Join(dir, "tasks.json"), b); err != nil {
		return false, fmt.Errorf("save download checkpoint: %w", err)
	}
	e.writtenSeq = seq
	return true, nil
}

func (e *Engine) saveLocked() error {
	state := e.buildCheckpointLocked()
	e.checkpointSeq++
	seq := e.checkpointSeq
	if _, err := e.writeCheckpoint(e.dir, state, seq); err != nil {
		return err
	}
	e.savedCheckpoint = state
	e.savedCheckpointSeq = seq
	e.lastCheckpointAt = e.engineNow()
	e.checkpointErr = nil
	return nil
}

type checkpointChange uint8

const (
	checkpointUnchanged checkpointChange = iota
	checkpointCountersOnly
	checkpointImmediate
)

func sameSavedTaskCore(a, b *savedTask) bool {
	at, bt := a.Task, b.Task
	at.Context, bt.Context = nil, nil
	at.Prefetched, bt.Prefetched = nil, nil
	return at == bt &&
		a.Policy.Paused == b.Policy.Paused &&
		a.Policy.ManuallyStopped == b.Policy.ManuallyStopped &&
		a.Policy.AutoStopped == b.Policy.AutoStopped &&
		a.Policy.SeedTarget == b.Policy.SeedTarget &&
		a.Policy.RatioTarget == b.Policy.RatioTarget &&
		a.Name == b.Name &&
		a.InfoHash == b.InfoHash &&
		a.TotalBytes == b.TotalBytes &&
		a.Complete == b.Complete &&
		slices.Equal(a.AppliedExtra, b.AppliedExtra) &&
		slices.Equal(a.AppliedRemote, b.AppliedRemote) &&
		slices.Equal(a.AppliedBuiltin, b.AppliedBuiltin)
}

func sameSavedTaskCounters(a, b *savedTask) bool {
	return a.CompletedBytes == b.CompletedBytes &&
		a.Policy.DownloadedBytes == b.Policy.DownloadedBytes &&
		a.Policy.UploadedBytes == b.Policy.UploadedBytes &&
		a.Policy.SeedingTime == b.Policy.SeedingTime
}

func (e *Engine) checkpointChangeLocked() checkpointChange {
	saved := &e.savedCheckpoint
	if e.checkpointErr != nil || saved.Version != 3 ||
		len(saved.Tasks) != len(e.tasks) || len(saved.Removing) != len(e.removals) {
		return checkpointImmediate
	}
	change := checkpointUnchanged
	var previousOrder uint64
	for i := range saved.Tasks {
		task := &saved.Tasks[i]
		j := e.tasks[task.ID]
		if j == nil || j.queueOrder < previousOrder || !sameSavedTaskCore(task, &j.savedTask) {
			return checkpointImmediate
		}
		if !sameSavedTaskCounters(task, &j.savedTask) {
			change = checkpointCountersOnly
		}
		previousOrder = j.queueOrder
	}
	for i := range saved.Removing {
		task := &saved.Removing[i]
		j := e.removals[task.ID]
		if j == nil || !sameSavedTaskCore(task, &j.savedTask) {
			return checkpointImmediate
		}
		if !sameSavedTaskCounters(task, &j.savedTask) {
			change = checkpointCountersOnly
		}
	}
	return change
}

func (e *Engine) needsPeriodicCheckpointLocked(now time.Time) bool {
	switch e.checkpointChangeLocked() {
	case checkpointImmediate:
		return true
	case checkpointCountersOnly:
		if e.lastCheckpointAt.IsZero() {
			return true
		}
		elapsed := now.Sub(e.lastCheckpointAt)
		return elapsed < 0 || elapsed >= e.counterCheckpointInterval()
	default:
		return false
	}
}

func (e *Engine) saveChangedLocked() error {
	if !e.needsPeriodicCheckpointLocked(e.engineNow()) {
		return nil
	}
	return e.saveLocked()
}

func atomicWrite(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".checkpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(b)
	err = errors.Join(writeErr, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// canonicalPath resolves the longest existing prefix. Windows can report a
// junction's newly created child as missing even though EvalSymlinks resolves
// the junction itself, so resolving one component at a time keeps configured
// aliases usable without accepting the alias as the payload location.
func canonicalPath(path string) (string, error) {
	path = filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	resolved, parentErr := canonicalPath(parent)
	if parentErr != nil {
		return "", parentErr
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}

func overlappingFolders(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func foldersConflict(a, b Task) bool {
	return overlappingFolders(a.Folder, b.Folder) && !(a.Shared && b.Shared && a.Folder == b.Folder)
}

func folderSortKey(folder string) string {
	cleaned := filepath.Clean(strings.ToLower(folder))
	return strings.ReplaceAll(cleaned, string(os.PathSeparator), "\x00")
}

func hasFolderConflict(tasks []Task) bool {
	if len(tasks) < 2 {
		return false
	}
	type folderEntry struct {
		key  string
		task Task
	}
	ordered := make([]folderEntry, len(tasks))
	for i, task := range tasks {
		ordered[i] = folderEntry{key: folderSortKey(task.Folder), task: task}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].key != ordered[j].key {
			return ordered[i].key < ordered[j].key
		}
		if ordered[i].task.Shared != ordered[j].task.Shared {
			return ordered[i].task.Shared
		}
		return ordered[i].task.Folder < ordered[j].task.Folder
	})
	for i := 1; i < len(ordered); i++ {
		if foldersConflict(ordered[i-1].task, ordered[i].task) {
			return true
		}
	}
	return false
}

func checkSavedFolder(folder string) error {
	canonical, err := canonicalPath(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !samePath(canonical, folder) {
		return errors.New("content folder changed since admission")
	}
	return checkFolder(folder)
}

type noStorage struct{}

func (noStorage) OpenTorrent(context.Context, *metainfo.Info, metainfo.Hash) (storage.TorrentImpl, error) {
	return storage.TorrentImpl{}, errors.New("per-task content folder required")
}
