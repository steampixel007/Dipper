package core

import (
	"context"
	"errors"
	"time"
)

var (
	ErrClosed       = errors.New("core is closed")
	ErrNotFound     = errors.New("subscription not found")
	ErrTaskNotFound = errors.New("download task not found")
	ErrExists       = errors.New("subscription already exists")
	ErrStale        = errors.New("subscription changed during check")
)

type Anime struct{ ID, Title, Cover, Summary, Day string }
type Group struct {
	ID, Name string
	Count    int
}
type Resource struct {
	ID, Title, Published, Magnet, TorrentURL string
	Size                                     int64
}

type Rule struct {
	All           []string
	None          []string
	Any           [][]string
	Version       *ReleaseVersion `json:",omitempty"`
	VersionFormat int             `json:",omitempty"`
}

type MatchResult struct {
	Matches bool
	Reason  string
}

type FeedFunc func(context.Context, string, string) ([]Resource, error)

// Ensure must be idempotent by Hash, durably accept a task before returning nil,
// and observe Context so Close can cancel an in-flight submission. Remove must
// forget the task by Hash and tolerate being called for a task it does not
// hold: startup recovery replays removals a crash interrupted, and the
// downloader may have already finished its half.
type Downloader interface {
	Ensure(DownloadTask) error
	Remove(hash string) error
}

// TorrentPrefetcher is optionally implemented by a Downloader that reads HTTP
// torrent metadata during Ensure, allowing core to overlap bounded metadata
// fetches before admitting tasks in deterministic order.
type TorrentPrefetcher interface {
	PrefetchTorrent(ctx context.Context, task DownloadTask) ([]byte, error)
}

type DownloadTask struct {
	Hash            string
	AnimeID         string
	SubscriptionID  string
	Resource        Resource
	Directory       string
	SharedDirectory bool            `json:",omitempty"`
	Torrent         []byte          `json:"-"`
	TorrentErr      error           `json:"-"`
	Context         context.Context `json:"-"`
}

const MaxDownloadLimit = 10

type Settings struct {
	DownloadRoot     string
	UploadLimitBytes int64
	UploadUnlimited  bool `json:",omitempty"`
	DownloadLimit    int  `json:",omitempty"`
	// Zero selects the default hour. The legacy value -1 has no time limit.
	SeedMinutes       int64 `json:",omitempty"`
	SeedTimeUnlimited bool  `json:",omitempty"`
	// ProxyMode is one of the proxy package's mode constants; ProxyURL is
	// the address ProxyMode "custom" uses.
	ProxyMode string `json:",omitempty"`
	ProxyURL  string `json:",omitempty"`
	// SeedRatio stores the stop multiple as x:1, or empty for the default 1:1.
	SeedRatio          string `json:",omitempty"`
	SeedRatioUnlimited bool   `json:",omitempty"`
	// ExtraTrackers is the raw user tracker text, one announce URL per line;
	// whitespace, commas and semicolons also separate entries.
	ExtraTrackers             string        `json:",omitempty"`
	TrackerLists              []TrackerList `json:",omitempty"`
	DisabledTrackers          []string      `json:",omitempty"`
	AutomaticTrackersDisabled bool          `json:",omitempty"`
}

type TrackerList struct {
	URL       string
	Disabled  bool `json:",omitempty"`
	Trackers  []string
	FetchedAt time.Time
}

type Options struct {
	Feed             FeedFunc
	Downloader       Downloader
	DownloadRoot     string
	Interval         time.Duration
	RetryBase        time.Duration
	RetryMax         time.Duration
	DisableScheduler bool
	Now              func() time.Time
}

type ItemStatus string

const (
	ItemPending    ItemStatus = "pending"
	ItemDownloaded ItemStatus = "downloaded"
	ItemExcluded   ItemStatus = "excluded"
	ItemSkipped    ItemStatus = "skipped"
)

type Item struct {
	Resource  Resource
	Hash      string
	Status    ItemStatus
	Read      bool
	Reason    string
	Explicit  bool
	Attempts  int
	LastError string
	NextRetry time.Time
}

type Subscription struct {
	ID          string
	Anime       Anime
	Group       Group
	Rule        Rule
	Directory   string
	Paused      bool
	Revision    uint64
	CreatedAt   time.Time
	LastCheck   time.Time
	LastSuccess time.Time
	NextCheck   time.Time
	LastError   string
	Failures    int
	Items       map[string]Item
}

type TaskRecord struct {
	Task        DownloadTask
	Accepted    bool
	Independent bool `json:",omitempty"`
	// Removing marks a removal the user confirmed whose downloader half may
	// not have finished; startup recovery completes it (recoverRemovals).
	Removing         bool `json:",omitempty"`
	RemoveRedownload bool `json:",omitempty"`
	Attempts         int
	LastError        string
	NextRetry        time.Time
	UnownedFile      bool   `json:",omitempty"`
	ConflictPath     string `json:",omitempty"`
	ConflictFolder   string `json:",omitempty"`
}

func (r TaskRecord) NeedsManualRetry() bool {
	return !r.Removing && r.LastError != "" && r.NextRetry.IsZero()
}

type WatchRecord struct {
	TaskHash     string    `json:"taskHash"`
	FileKey      string    `json:"fileKey,omitempty"`
	PositionSec  float64   `json:"positionSec,omitempty"`
	DurationSec  float64   `json:"durationSec,omitempty"`
	Watched      bool      `json:"watched,omitempty"`
	WatchedAt    time.Time `json:"watchedAt,omitempty"`
	LastPlayedAt time.Time `json:"lastPlayedAt,omitempty"`
	CompletedAt  time.Time `json:"completedAt,omitempty"`
}

type State struct {
	Settings      Settings
	Anime         []AnimeRecord
	Subscriptions []Subscription
	Tasks         []TaskRecord
	Watch         []WatchRecord
}

type AnimeRecord struct {
	Anime            Anime
	Directory        string
	GroupDirectories map[string]string `json:",omitempty"`
}
