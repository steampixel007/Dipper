# core

`internal/core` owns the model a subscription is made of and the state it lives
in. It has no UI dependency: the window calls it, it never calls the window.

## What it owns

- The subscription model: an anime, a fansub group, a matching rule, and the
  items seen so far.
- Identity: how a resource is told apart from another resource.
- The scheduler: when each subscription is checked next.
- The delivery outbox: what has been handed to the downloader, and what has not.

## Files

| File | Holds |
| --- | --- |
| `types.go` | `Anime`, `Group`, `Resource`, `Rule`, `Item`, `Subscription`, `TaskRecord`, `Options`, `TorrentPrefetcher`, and the sentinel errors |
| `store.go` | `Core`, SQLite open and schema, the in-memory `diskState`, transactions, directory naming |
| `state_updates.go` | Incremental subscription check and item delivery updates (`core_state_updates`) and `RefreshSince` history |
| `watch.go` | Per-task and per-file watch progress (`core_watch`), batch watched marking, and completion timestamps |
| `engine.go` | `CreateSubscription`, `Check`, `DownloadExisting`, `UpdateRule`, `SetPaused`, `RemoveSubscription`, `RemoveTask`, `DeleteTask`, `ResetTask`, `RetryPending`, the scheduler and `flush` |
| `rules.go` | `Normalize`, `NormalizeRule`, `Match`, `ParseEpisode`, `SuggestWords` |
| `release_version.go`, `release_metadata.go` | Normalized version fields and explanations for literal release-title terms |
| `release_episodes.go` | Episode ranges, collection labels, episode coverage for automatic checks and movie labels |
| `tags.go` | `ReleaseTags`: recognized resolution, codec, container, source, audio, subtitle (compound and standalone), version and collection (合集/全集) labels; every emitted word is a literal substring of the title |
| `hash.go` | `ResourceHash`, `resolveHash`, the bencode reader that derives a torrent's v1 info hash |
| `download_root.go`, `video_*.go` | The default download root per platform |
| `internal/proxy` | The proxy modes settings and HTTP requests share |

## State

One SQLite file holds everything. Four tables:

- `core_state` — a single row, `id=1`, whose `body` is the whole `diskState`
  marshalled as JSON: settings, anime, subscriptions.
- `core_state_updates` — incremental subscription check timestamps/errors (empty
  `item_key`) and item delivery state updates (`(subscription_id, item_key)`),
  folded into `diskState` on load and cleared whenever `core_state` is rewritten
  in full.
- `core_tasks` — one row per BT info hash, the delivery outbox.
- `core_watch` — one row per `(task_hash, file_key)` storing playback position,
  duration, watched state, and first completion time (`WatchRecord`).

The database opens with `journal_mode=WAL`, `synchronous=FULL`, a 5000 ms
`busy_timeout`, and `SetMaxOpenConns(1)`. **The single connection is load-bearing**:
every mutation takes `c.mu` through `commitTx`. The `transaction` helper loads
`core_state`, applies the callback and rewrites the whole `diskState` row.
Resolution, delivery, deletion, reset and retry stage changes to existing
subscription items in `core_state_updates` alongside the corresponding task
writes. After SQLite commits, the core replaces those items in its private
cache under the same lock. Snapshots and undo records own separate item maps.
Adding resources or assigning a new group directory still requires a full
checkpoint. Read-only paths use `c.readTx` or `c.readTablesTx`,
which roll back without committing or advancing the snapshot revision. Two
connections would let two read-modify-write cycles interleave and lose one.

Full snapshots reuse ordered task and watch rows under `c.mu`. Task writes
invalidate their hashes before executing, so even a rollback forces a fresh
read. Watch commits invalidate the affected task/file keys. Only read
transactions refill these caches. A small change reloads the affected keys
and merges them in primary-key order. More than 64 keys or one quarter of
the cached rows triggers a full scan. Snapshots, task lists and startup
replay copy the slices before releasing the lock. This trades resident
memory for less decoding when the library changes.

`diskState` keeps subscriptions in a map keyed by subscription ID and anime in a
map keyed by anime ID. A `Subscription.Items` map is keyed by the resource's
identity (`resourceKey`), not by position.

## Identity

A resource is identified by the first of these that is available:

1. its `ID` from the source,
2. the v1 BT info hash,
3. its torrent URL.

`ResourceHash` reads the hash out of a magnet link's `xt=urn:btih:` parameter,
accepting both the 40-character hex and the 32-character base32 form, and
rejecting a magnet that carries two different info hashes. A resource whose hash
is only knowable by downloading a `.torrent` gets `resolveHash`, which fetches it
under an 8 MiB cap and hashes the `info` dictionary from the bencode.

A resource with no hash yet is still accepted: `flush` resolves it later and
records the failure in the item if it cannot. This is why `Item.Hash` may be
empty while `Item.Status` is `pending`.

## Matching

`Match` checks a saved `Version`, when present, against the normalized release
fields parsed from the title. Those fields form one signature, including
unmarked fields. Equivalent spellings share a signature, and a missing or
changed field can put a release outside that version. The resource preview
reuses the cached parse of the title. Future RSS checks use the same parser
and comparison. At initialization the parser extracts required literals from
label expressions. It can skip a regular expression only when every possible
literal alternative is absent. Patterns without such a guarantee run normally.
When several literals qualify, a required prefix such as `bd` can rule out
a source label even if the title contains a common resolution like `1080`.
Script-specific subtitle expressions start scanning at the first possible
marker, including the preceding byte for an opening bracket.

New version rules store the parser format with their signature. Rules saved
without a format still match the same titles using their original parser.
Current signatures distinguish subtitle delivery, subtitle codecs, explicit
languages and absent-subtitle labels. They also distinguish video profile,
level, tier, scan mode, frame rate and dynamic range when the title provides
that information. A generic Chinese subtitle label leaves the script unknown.

The preview groups ranges and explicit batch labels as collections. Follow
checks skip batches and ranges of three or more episodes, marking them read
without a download task. An unlabelled pair of consecutive episodes can match
the single-episode version and keyword rule. Singles in the same feed are
processed first. If pending or accepted items in the subscription already
cover both episodes under the current version and keyword rules, the pair
is skipped. Manual downloads outside those rules do not count. If either
episode is missing, the whole pair can be downloaded. Explicit selections,
including `DownloadExisting`, can still request a collection.

`Match` also normalizes the title and the keyword rule, then applies three
groups in order:

- `All` — every word must appear.
- `None` — no word may appear.
- `Any` — for each group, at least one word must appear.

`Normalize` folds ASCII case and full-width ASCII into ASCII, and converts the
ideographic space to a normal space. It deliberately does not fold anything else:
script and punctuation differences outside that range keep their literal
meaning. This matters for a Chinese catalog where `简` and `繁` are different
words, not spelling variants.

`ParseEpisode` supplies single episode numbers for the window and for checking
pair coverage. `SuggestWords` and `ReleaseTags` are for the window. An episode
number is never part of resource identity.

`ParseReleaseContent` identifies numbered episodes, marked features, features
bundled with extras, and standalone extras. Extra markers take precedence
over a number or movie title. An incidental mention of a next-episode
preview in a subtitle note preserves the numbered episode. A film title alone gets the generic 剧场版
label. The initial selection and later checks automatically take matching
episodes and confirmed features, including bundled extras. Standalone extras
and unclassified releases require a manual selection. Follow checks record
them as read and skipped. These decisions apply to newly discovered items.

`testdata/mikan-release-titles.tsv` contains 2,709 distinct release titles
across 18 Mikan anime pages and 59 source group IDs. It combines 1,194
titles collected from public detail pages with entries from existing source
probe snapshots. The fixture keeps the anime ID, group ID and title. The
coverage test reports field presence for this corpus. The annotation and
metadata tests verify the values of explicit labels. Their accuracy applies to
the checked labels in the fixture. Ambiguous signatures and collections
remain available in the original-title workflow.

`testdata/mikan-release-audit.tsv` captures titles from Mikan Public API v1 on
2027-01-01. It spans all 14 catalog years from 2013 through 2026. Mikan returned
entries for autumn only in 2013 and for all four quarters in each later year.
The sampler divides each catalog sorted by anime ID into segments and selects
works with releases from those segments. The newly added titles were published
in the work's sampled catalog year. The sampler checks the first release page
and tries a second if the first has no releases from that year. Both rounds
keep up to four distinct titles per group per work. Rows record the catalog
quarter, anime ID, group ID and title. The offline test requires every year to
have at least 10 works, 75 titles and 75 explicit marker checks. It reports
marker results by year and by field.

Dimensions without a scan suffix leave the scan mode unspecified. Only
conflicting explicit scan modes make an otherwise identical resolution
ambiguous. Subtitle codecs are deduplicated and sorted before they become
part of a version signature, so label order does not affect matching.
Specific Chinese script labels take precedence over a generic Chinese label
when both describe the same release. Frame rates with trailing fractional zeros
and whole codec levels such as `L4.0` share a signature with their shorter
spelling. The literal title tags keep the original spelling.
Compact subtitle markers such as `简日内嵌` and `繁简英日内封字幕` contribute each
language to the same signature as the expanded subtitle labels.

`testdata/mikan-release-targeted.tsv` records the search term, anime ID, group
ID and title for 53 additional Mikan search results collected on the same day.
These cases exercise rare title patterns separately from the catalog sample.
The catalog and search snapshots store titles and source IDs only. Tests run
entirely offline.

## Revision and cancellation

Every subscription carries a `Revision`. `UpdateRule` and `SetPaused` increment
it and cancel any operation watching the old one. A check captures the revision
before fetching and refuses to commit if it changed (`ErrStale`) — otherwise a
slow check would write items under a rule the user has already replaced.

## The scheduler

`Start` runs one goroutine: an initial `flush` with `replay`, then `schedule`
unless `DisableScheduler` is set. `schedule` sleeps until the earliest of the
next subscription check, the next pending-item retry, the next failed-task
retry, or `Interval`, and is woken early by `signal` after any mutation.

`backoff` doubles from `RetryBase` up to `RetryMax`. Both a failed check and a
failed submission use it. A permanent file conflict waits for an explicit retry
and does not count as a failed subscription check.

## The outbox

`flush` is the only path that hands a task to the downloader. It holds the
single-slot `delivery` channel for its whole run, so two flushes never run at
once. That slot is the ordering point for every admission and removal:
`RemoveTask` and `recoverRemoval` keep it across their tombstone and finalize,
and the transactions that record an explicit intent (`CreateSubscription`,
`DownloadExisting`, `check`) hold it until the intent is committed and released
before calling `flush`, which takes it again. The lock order is always delivery,
then `c.mu`; `c.mu` is never held while waiting for the slot. For each pending
item it:

1. resolves the hash if it has none (overlapping up to four HTTP `.torrent`
   reads across pending items and retaining the fetched bytes for admission),
   recording a failure on the item if that fails;
2. writes the hash and clears the error;
3. copies the status from an earlier item with the same hash, unless the item
   was selected explicitly;
4. enqueues a `TaskRecord` if the item is still pending.

An explicit item with a resolved hash, no retry state and an existing
deliverable pending task has already completed these steps. The scheduler
retains subscription deadlines, revisions, pause state, pending items and
tasks awaiting acceptance, retry or removal. Watch changes, including first
completion timestamps, keep this snapshot valid. Checking an unchanged feed
still retries pending work and records the result once. The new check
deadline is published in a copy
of the schedule after commit. Other successful commits invalidate it under `c.mu`.
Startup recovery and replay share one read of all tasks, including accepted
ones. A commit during recovery forces replay to refresh. Delivery skips watch
history and checks the revision under the transaction lock before reusing
decoded subscription state after each `Ensure`. Each acceptance still commits
independently. `delivery_performance_test.go` checks idle passes, replay,
new work, the commit count and edits during delivery.

Then, when the downloader implements `TorrentPrefetcher` and multiple unaccepted
tasks carry HTTP torrent URLs without already-resolved bytes, `flush` prefetches
their metadata with at most four concurrent requests under each task's
cancellable delivery registration before admitting tasks sequentially in hash
order. For each task record not yet accepted, it calls `Downloader.Ensure` and
writes the result back to the task and to every pending item sharing its hash
(persisting subscription item transitions incrementally to `core_state_updates`).
The downloader contract in `types.go` is the reason this can be retried:
`Ensure` must be idempotent by hash and must durably accept the task before
returning nil. A permanent collision with a claimed or unowned file marks the
matching items skipped and read, clears their retry deadlines, and preserves the
existing file. The task record remains for visibility and manual recovery.
`RetryTask` holds the delivery slot while resetting the selected task and its
matching items, then submits that hash to the original directory.
`RetryTaskAfterDeletingConflict` also checks the confirmed path and physical
directory recorded with the conflict under that slot, then calls the
downloader's deletion operation before resetting and submitting the task to
its original configured directory. If deletion fails, the task remains
blocked. Older conflict records without the physical directory require a
fresh retry before offering deletion.

## Using it

`core` has no UI dependency. `Open(path, Options)` initializes SQLite and returns
`*Core`; call `Start()` after the feed and downloader are ready. `Start` is
idempotent and returns immediately. `Close` cancels active work, waits for it,
then closes SQLite. Shut the downloader down **after** closing core.

```go
kernel, err := core.Open(databasePath, core.Options{
    DownloadRoot: root,
    Feed: func(ctx context.Context, animeID, groupID string) ([]core.Resource, error) {
        items, err := sourceClient.Feed(ctx, animeID, groupID)
        if err != nil {
            return nil, err
        }
        out := make([]core.Resource, len(items))
        for i, item := range items {
            out[i] = core.Resource{
                ID: item.ID, Title: item.Title, Published: item.Published,
                Magnet: item.Magnet, TorrentURL: item.TorrentURL, Size: item.Size,
            }
        }
        return out, nil
    },
    Downloader: adapter,
})
```

The adapter implements `Ensure(core.DownloadTask) error`. It maps `Hash` to the
downloader's task ID and `Directory` to its folder, preserves `Context`, and
passes `Resource.Magnet` and `Resource.TorrentURL` through. `Hash` is a lowercase
40-character BT v1 info hash. A source resource ID and a torrent filename are
never treated as a BT identity.

An opaque torrent is fetched through a shared pooled HTTP client (`proxy.Func`
and idle connection timeout, closed on `Core.Close`) with cancellation, a
30-second timeout and an 8 MiB limit, and the exact bencoded `info` bytes
determine the hash. Core persists a magnet for that confirmed hash, and the
downloader must verify any torrent it fetches against the expected hash.

Public actions:

```go
CreateSubscription(ctx, anime, group, rule, completeHistory, selectedIDs) (Subscription, error)
DownloadExisting(ctx, subscriptionID, history, selectedIDs) (saved bool, err error)
UpdateRule(ctx, subscriptionID, rule) error
SetPaused(ctx, subscriptionID, paused) error
RemoveSubscription(ctx, subscriptionID) error
RemoveSubscriptionWithUndo(ctx, subscriptionID) (RemovedSubscription, error)
RemoveSubscriptionAndTasks(ctx, subscriptionID, hashes, remove) (bool, error)
RestoreSubscription(ctx, removed) error
DeleteTask(ctx, hash) error
ResetTask(ctx, hash) error
Check(ctx, subscriptionID) error
RetryPending(ctx) error
PreviewDirectory(anime) (string, error)
Snapshot() (State, error)
SnapshotSince(revision) (*State, uint64, error)
RefreshSince(revision) (Refresh, error)
GetSettings() (Settings, error)
SetSettings(settings) error
Subscriptions() ([]Subscription, error)
ListTasks() ([]TaskRecord, error)
Anime() ([]AnimeRecord, error)
WatchRecordsForTask(ctx, taskHash) ([]WatchRecord, error)
RecordWatchProgress(ctx, taskHash, fileKey, positionSec, durationSec, watched) error
SetWatched(ctx, taskHash, fileKey, watched) error
SetWatchedBatch(ctx, taskHashes, watched) error
SetWatchedTargetsWithUndo(ctx, targets, watched) ([]WatchChange, error)
RestoreWatchedTargets(ctx, changes) (skippedTasks int, err error)
RecordTaskCompleted(ctx, taskHashes) error
Start() error
Close() error
```

`Snapshot` is an independent read transaction and is safe to call from a UI
worker. `SnapshotSince` returns the same independent state together with an
instance-local revision. The revision advances after a successful committing
write transaction, including watch records; read-only queries and no-op writes
do not commit or bump the revision. Passing the current revision returns nil
without querying SQLite. Settings, anime directories, subscriptions and
outbox task records are durable.

`RefreshSince` retains the last two consecutive watch transactions (covering
playback, first completion timestamps, manual marks, batches and undo)
together with the latest check status per subscription (`CheckUpdate`), even
when feed checks land between watch commits. It returns detached copies in
commit order, including explicit
deletions for watch records removed by undo. Initial reads, gaps beyond that
window and structural subscription/settings writes require a full snapshot.
Failed transactions leave the revision and refresh history intact. `CheckStatus`
reads one subscription's saved check fields without copying the full state.

`WatchRecordsForTask` reads only the requested task's watch records in file-key
order using the watch table's composite primary key.

The default upload limit is 1 MiB/s. A saved limit of zero means unlimited, and
the UI adapter must translate that to the downloader's unlimited value: core
persists the setting, the UI applies it to the running downloader.

`Settings.DownloadLimit` persists a choice from 1 to 10 simultaneous
downloads. An omitted or zero value selects the engine default of 3.

Proxy settings live in `Settings` beside the upload limit: `ProxyMode` is one
of `auto`, `direct` or `custom`, and `ProxyURL` is the address `custom` uses.
`auto` reads `*_PROXY` and then the system proxy (Internet Options on
Windows); `direct` goes without a proxy; `custom` requires an http, https or
socks5 address, which `proxy.Validate` checks before it is saved. Loopback is
never proxied. The setting is durable; the running source client, torrent
fetches and the BT engine's HTTP traffic pick it up through `proxy.Func`
without a restart.

Subscriptions are unique by anime and group. Creation takes the full fetched
history and an explicit selected-ID slice; `nil` selects nothing. Skipped,
excluded and pending items are committed atomically before any download is
submitted. An error after that commit returns a populated subscription, so the UI
refreshes rather than assuming the creation was rolled back. Pending items stay
unread on failure.

Task acceptance and the read transitions commit together, and the unique hash
table plus an idempotent downloader close the crash window between acceptance and
commit.

`Start` replays every accepted task — including those of paused subscriptions —
to restore transfers that were already running, and retries durable pending
intents. When an already-accepted task replays cleanly with no stored error
fields or pending subscription items to advance, `flush` skips writing back to
SQLite.

A paused subscription neither fetches nor marks items read. Pausing or changing a
rule cancels active checks and pending admission contexts, and the revision check
rejects an old response even when the source ignores cancellation. The downloader
must cooperate with cancellation. Transfers already accepted keep running. A
manual backfill on a paused subscription is saved pending until resume. A rule
edit preserves every existing item decision; an explicit `DownloadExisting`
overrides only the selected items and changes neither the rule nor the others.

Removing a subscription cancels its checks and drops its exclusive pending
admissions. By default, accepted transfers keep running and `Start` replays
them on restart. The anime directory record survives so a later subscription
gets the same folder.

The GUI uses `RemoveSubscriptionWithUndo` to capture the complete subscription
and the pending task records actually dropped by the transaction. Restoring
acquires the delivery slot, raises the saved revision and atomically restores
the subscription and pending records. An existing subscription ID or reused
task hash rejects the restore, preserving current intents. Accepted transfers
continue independently throughout the operation.

For confirmed file deletion, `RemoveSubscriptionAndTasks` rechecks the complete
ordered set of accepted hashes under the delivery slot. Each must belong to
this follow and have a pending or downloaded reference from it alone.
Independent tasks and existing removals are excluded. A changed set rejects
the operation with `ErrStale`. Cancellation and all removal tombstones commit
together before file cleanup begins. Each transfer then follows the single-task
removal and recovery rules below. A committed cancellation remains in effect
when individual cleanups fail.

Batch watched marking captures the previous and written task/file records in
the same transaction. Undo checks the current playback fields against the
written values. If a task or any of its affected file records changed since
marking, its related records are skipped. Newly recorded completion timestamps
survive undo, and a previously absent watch record is removed when it has no
completion metadata.

`DeleteTask` and `ResetTask` forget a single delivery. Both route through
`RemoveTask(ctx, hash, redownload, remove)`, which cancels the hash's pending
admissions, waits on the delivery channel so an in-flight `Ensure` has finished
before anything is forgotten, and only then updates core's records. With a
`remove` callback the caller deletes the transfer between those steps: a true
result finalizes core's records even when deleting the files reported a cleanup
error, and a false result keeps the saved intent so nothing is lost. `Start`'s
replay would otherwise submit a dropped record again.

The two stores cannot share one transaction, so the intent is made durable
first and recovered: `RemoveTask` commits a tombstone (`TaskRecord.Removing`,
with the redownload choice) before invoking the callback, holds the delivery
slot from the tombstone through the finalize, and clears its in-flight
`removing` marker before releasing the delivery slot so a waiting re-download
or flush never skips a fresh intent. A crash anywhere
after that commit leaves a record that `recoverRemovals` completes at startup
and on every scheduler cycle — it asks the downloader, through the
`Downloader.Remove` the interface now carries, to finish its half (the method
must tolerate a task it no longer holds), then finalizes the tombstone into
the chosen end state. Recovery re-reads the record under the same slot, so an
intent recorded since the scan is never swept up. A failing downloader
increments the record's `Attempts` before computing `NextRetry`, so the retry
delay escalates, and `flush` and the scheduler never submit tombstoned
records. An explicit intent recorded after a failed removal supersedes the
stale tombstone instead of waiting for recovery to finish it.
Deleted and reset items
return to the state the user chose: `DeleteTask` marks them skipped so neither
the scheduler nor a later check brings the download back, `ResetTask` marks them
pending so the next flush submits it fresh. Neither touches the disk; the
downloader's `Remove` deletes the transfer and its files.

A reset whose subscription is gone — RemoveSubscription deliberately keeps
accepted records — cannot borrow a subscription item, so the saved task becomes
an **independent intent** (`TaskRecord.Independent`): it keeps the original
source, folder and metadata, and `flush` submits it without a subscription.
`RemoveSubscription` preserves independent intents, and the scheduler includes
them in retry timing. This is what makes 删除并重新下载 work after cancelling
the subscription the task came from.

`CreateSubscription` holds a per-creation watcher while its first flush runs.
Removing, pausing or editing the rule during that first delivery cancels the
watcher; the closing transaction then keeps the committed result instead of
writing a zero-valued subscription back under the same ID, and a cancelled
delivery is not recorded as a check failure. Recreating the same subscription
with a fresh revision cannot un-cancel an earlier creation's watcher.

The default check interval is 15 minutes. A source or admission failure backs off
exponentially from 1 minute to 1 hour. A manual check and `RetryPending` retry
immediately. The scheduler never fetches complete history to backfill RSS gaps.

`PreviewDirectory` uses the same allocator as creation without persisting
anything. Subscriptions to the same anime share the first saved directory across
group, title and root changes. Different anime whose names collide get distinct
directories. A settings change or another creation between preview and commit
can change a new anime's allocation, so use the returned subscription's
directory after commit.

New tasks use a readable fansub directory below the anime directory and carry
`DownloadTask.SharedDirectory`. `AnimeRecord.GroupDirectories` saves the first
destination per group ID in the same transaction as the outbox insertion.
Sanitization and case-insensitive collisions get readable numeric suffixes;
saved task directories are reserved too, including legacy hash directories.
Hash identity still deduplicates the outbox across subscriptions. Replay,
retry and independent reset retain a task's saved folder and shared flag;
existing records are not migrated or moved.

## Tests

`internal/core` tests open a real SQLite file in `t.TempDir()` through
`openTest`, inject a `Feed` and a `Downloader`, and drive the clock through
`Options.Now`. A test that needs to observe a submission uses a fake downloader
that records what it was handed.

Points a change is expected to prove:

- A rule change mid-check discards the check's result (`ErrStale`), and the
  items it would have added are not written.
- Deleting a task while its admission is blocked cancels the admission: no
  transfer starts after the delete reports success.
- A reset with no surviving subscription resubmits the saved task on its own,
  including after a restart, into the original folder.
- Removing a subscription during creation's first delivery leaves no
  zero-valued subscription behind and re-creating the same ID works.
- A crash after the removal tombstone commits is completed by startup
  recovery: the engine half is re-asked, the record finalizes, and a
  failing downloader backs off without resubmitting the task, with each
  failed attempt moving the next one further out. The removal and redownload
  tests wait for startup work to finish before checking the committed records.
- A re-download that arrives while a removal is in flight, or after a failed
  removal left its tombstone, survives: it is submitted and recovery does not
  remove it.
- A permanent file conflict leaves the existing file intact and marks the
  matching item skipped and read without a retry deadline. An explicit retry
  after the conflict is cleared completes the original task, including after a
  restart.
- Two subscriptions pointing at the same hash submit one task, and both items
  end up downloaded.
- An item selected explicitly is downloaded even when an earlier item with the
  same hash was excluded.
- A subscription's directory is fixed when the subscription is created and does
  not move when the global root changes.
- Episodes in one group share a readable directory, distinct groups and anime
  stay separate, and renaming a group or recreating its subscription does not
  reallocate the saved path.
- Legacy task destinations survive replay and independent reset while new
  tasks use the group layout without colliding with saved legacy directories.

## Invariants a change must preserve

- Every mutation goes through `commitTx`, directly or via `transaction`
  or `writeTx`. No direct
  `db.Exec` outside `store.go`'s open path.
- A write that a reader could observe half-done is not allowed: structural
  changes rewrite `core_state` and clear `core_state_updates` in one
  transaction, while check-status and item-delivery transitions upsert
  `core_state_updates` atomically inside `commitTx`.
- `SetMaxOpenConns(1)` stays 1 unless the read-modify-write cycle is redesigned.
- A failed read, parse or hash is recorded as unknown, never as empty.
- A directory name is decided once per anime ID and never recomputed.
