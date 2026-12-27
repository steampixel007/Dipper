# downloader

`internal/downloader` runs the embedded BT client and decides when a task has
done its job. It implements `core.Downloader`, whose contract is in
`internal/core/types.go`.

## What it owns

- The BT client, its per-task lifecycle, and resume across restarts.
- Where a task's files live and how pieces map onto them.
- The download queue and the seeding stop policy.
- The shared upload limit.
- Supplemental tracker tiers and the per-task seeding-time target.

## Files

| File | Holds |
| --- | --- |
| `engine.go` | The engine, task registration, `PrefetchTorrent`, `PlayableFilesBatch`, the client's configuration, progress sampling, pause and resume, manual stop, removal; file listing and playback candidates resolve through the task root (`os.Root`), never following reparse points out of it |
| `batch_intent.go` | `BatchPause` and `BatchResume`: atomic single-checkpoint batch intent updates with rollback on save error |
| `restore.go` | `Config.DeferRestore` and `StartRestore`: deferred post-window attachment of saved active tasks outside `e.mu` |
| `storage.go` | `diskStorage`, `diskTorrent`, `diskPiece`: path safety and piece-to-file mapping |
| `ownership.go` | Durable per-task file claims, shared-folder collision checks and per-file cleanup |
| `safety_windows.go`, `safety_other.go` | Reparse-point and hard-link checks for payload files |
| `policy.go` | `policyState`: byte counters, seeding time, and the stop decision |
| `queue.go` | Download slot allocation, task order, and idle rotation |
| `trackers.go` | The public tracker list appended to every admitted task |
| `../../internal/trackers` | Fetching, validating and caching the remote public tracker list |
| `platform_windows.go`, `platform_other.go` | The platform-specific pieces of the engine |

## The `Ensure` contract

`core` calls `Ensure(task)` and expects three things, which the type comment in
`internal/core/types.go` states:

1. **Idempotent by hash.** The same hash may be submitted again after a restart
   or a retry; the second call must not start a second copy.
2. **Durable before returning nil.** Once `Ensure` returns nil the task is
   accepted, and a crash must not lose it. `core` writes `Accepted` into its
   outbox only after the call returns.
3. **Observes the context.** A cancelled context means `core` no longer wants
   this task — the subscription was paused or removed. The engine must stop.

Replaying `Ensure` for the same ID and folder keeps the task's pause and manual
stop intent. The tracker list and URL parameters may differ between calls; a new
magnet is still checked for identity. A repeat submission does not fetch a
changed URL again just to check it.

`Pause`, `Stop` and `Resume` change a task's durable intent (`BatchPause` and
`BatchResume` apply the same transition across multiple IDs in a single
checkpoint write, rolling back in-memory policy and queue order if the save
fails). Resuming or starting a deferred restored task prepares and reads cached
or HTTP metadata outside `e.mu`, guarded by a per-task start generation so an
intervening `Pause`, `Stop`, `Remove` or `Close` cancels the start immediately.
When `Config.DeferRestore` is enabled, `New` loads checkpoints and file claims
without attaching active torrents until `StartRestore` runs in the background.
`PlayableFilesBatch` resolves playable files across multiple tasks in one call,
reusing verified `os.Root` handles and directory listings per shared folder
while keeping per-task completion and ownership checks independent. A manual stop is
allowed on a task that has not finished: it detaches the torrent, halts the
payload, and keeps the verified pieces, so a later `Resume` continues instead of
starting over. `Resume` clears both the pause and the manual stop.

`Remove` forgets a task: it drops the torrent and atomically moves it from the
active checkpoint into a removal journal before deleting its claimed files and
saved metadata. Cleanup never recursively deletes a shared folder; sibling
tasks and unclaimed files remain. A failure after that commit is reported as
`ErrRemoveCleanup`; callers must still forget their delivery record. The file
claim and journal entry survive incomplete cleanup so startup or a subsequent
removal can retry it. Errors before the commit leave the task registered.
Directories claimed by a task are cleaned even when their files are already
gone, so a payload the user deleted does not leave a non-shared folder that
blocks the removal behind a permanent cleanup error.
Submitting the same hash again re-verifies what survived after cleanup. The piece
completion database keeps the removed task's rows — the completion API exposes
no way to delete a torrent's rows, and admission sets
`IgnoreUnverifiedPieceCompletion`, so a re-added task re-verifies those pieces
instead of trusting them.

When both a magnet and a torrent URL are given, metadata is fetched over HTTP
first through a shared pooled HTTP client (`proxy.Func` and idle connection
timeout, closed on `Engine.Close`), or supplied ahead of time via
`PrefetchTorrent` / `Task.Prefetched` so batch admissions overlap up to four
HTTP metadata reads before sequential admission; the two hashes are compared, and the
trackers and explicit peers are merged. When full metadata is present on
admission, `Name` and `TotalBytes` populate immediately before the initial
checkpoint. If the fetch fails it falls back to the
magnet; an identity mismatch fails outright, and a cancelled context does not
fall back. The metadata request has a 30-second timeout and a 16 MiB cap.

The default supplemental source is the automatically refreshed public list
(`internal/trackers`, currently XIU2/TrackersListCollection's `best.txt` via a
CDN mirror with the upstream raw file as fallback). The engine appends the user
tier and then the recommended tier after the task's own trackers, skipping
URLs a previous tier already carries. It applies the tiers on first admission,
on restart from persisted metadata, and to a magnet fetched over HTTP.
The host refreshes the remote list at most once a day, in the background after
startup, and never blocks admission on it: the cached list covers the run until
a refresh succeeds, and a refresh that fails, returns an oversized body, or
carries one line that is not an announce URL is rejected wholesale, keeping the
previous cache. `SetRemoteTrackers` and `SetTrackerSettings` update the
supplemental metadata tiers and add newly configured announce URLs to running
tasks. The torrent client can retain registered announcers after their URLs
are removed from the metadata. Restarting Dipper applies removals to those
tasks without interrupting transfers when settings are saved.
The user tier combines manual addresses with cached members of added list
subscriptions and removes duplicates. The application checks for stale
subscriptions at startup and hourly, refreshes them after 24 hours, and retains
the last successful list when a refresh fails.
`reconciledTiers` preserves each torrent's own tiers and rebuilds the user and
recommended tiers. An address deleted in settings is excluded from both
supplemental tiers until it is added back, including after a refresh.
Deleting the recommended list stops scheduled refreshes and excludes its
cached addresses at startup and when an in-flight refresh completes. The
cache remains available if the list is added back. The checkpoint
records the injected addresses in each tier so they can be identified when
loading cached metadata. Restore removes any recorded legacy built-in
addresses from the cache before applying current settings. For version 1 and
2 checkpoints it assumes the four historical built-in addresses were added
by the engine. Restored magnet addresses are merged from the original magnet
before applying the current settings.

The context only governs admission and the metadata request. Once a task is
admitted its lifetime belongs to the engine, so a cancelled admission context
does not stop a transfer that already started.

## Task states

`Snapshot.Status` is one of `queued`, `metadata`, `downloading`, `seeding`, `paused`,
`stopped`, `completed`, `error`. `completed` means the policy stopped it;
`Complete` is a separate field saying the files have been verified whole. A
snapshot reports speeds in bytes per second and `Progress` in 0–1.
`SnapshotIfChanged` compares the same fields against the caller's previous
snapshot. It reuses that slice on an idle poll, clones it when a field
changes, and rebuilds ID order when task membership changes.

The engine permits three concurrent payload downloads by default. It fills
slots in admission order and saves that order in the task checkpoint, using
the existing stored order for older checkpoints. Waiting torrents may resolve
metadata but cannot transfer payload. Completing, pausing, stopping, failing,
or removing a task frees its slot. Resuming a paused or stopped task, or
retrying a failed task, enters at the tail. Seeding uses no download slot.
Each scheduling pass sorts only incomplete tasks eligible for a slot. The
checkpoint still orders every task. `snapshot_performance_test.go` checks that
a finished library needs no temporary queue allocation.

A settings change takes effect immediately. Lowering the limit sends the
newer downloads back to waiting with their pieces intact. If a waiting task
can take its place, an active download with ten observed online minutes
without progress moves to the tail. Offline time, suspension and missed
sampling windows do not count toward those minutes.

Only v1 and hybrid torrents that carry a v1 hash are accepted. A v2-only
torrent is refused with an error.

## Persistence

`Config.DataDir` holds `tasks.json`, replaced atomically; `files.json`, the
durable file claims; one `.torrent` per task, named by the SHA-256 of the task
ID; and a piece completion database under `pieces/`. The version 3 checkpoint
contains active tasks and pending removals. Versions 1 and 2 still load.
Their saved task folders remain unchanged, and saved torrent metadata supplies
the legacy file manifest for version 1.

The engine samples every 500 ms and writes compact JSON checkpoints outside
`e.mu` under a dedicated serialization lock fenced by monotonic sequence
numbers so newer saves cannot be overwritten. Structural or state changes
(task or removal membership, queue order, metadata arrival, completion,
pause/stop/auto-stop, seed/ratio targets, tracker tiers, or a prior checkpoint
error) trigger persistence on that sample, while counter-only changes
(`CompletedBytes`, `DownloadedBytes`, `UploadedBytes`, `SeedingTime`) are
throttled to at most once every 20 seconds. A failed checkpoint is retried on
the next sample. Explicit durability operations — admission, pause, stop,
resume, removal and a clean `Close` — write the checkpoint synchronously and
flush any throttled counters. A crash can lose the payload and seeding-time
counters accumulated since the last checkpoint (up to the 20-second counter
throttle window); recovery re-verifies the files' pieces rather than trusting
the checkpoint. Pause, manual stop and auto-stop survive a restart. A clean
`Close` does not change the user's intent, and resuming a running task does
not count the down time or double-count.

The state directory and any content folder must not contain one another.
Nested task folders are refused. Two tasks may use the exact same folder only
when both explicitly carry the shared-folder flag; legacy tasks retain exclusive
folders. These checks run when a task is admitted.

## Storage

New core tasks use `anime-title/fansub-group/`; older tasks retain their saved
destinations. The engine hands the torrent library a `diskStorage` rooted at
the supplied destination. Torrent file names and internal directories remain
unchanged, including a multi-file release's own root and subtitle tree.

Before creating payload files, storage atomically persists an ownership claim
for the task's metadata paths and lengths. Claims stay reserved while paused or
stopped and across restarts. A different task cannot claim the same file or a
file/directory prefix, even with different casing. Shared admission also refuses
an existing unclaimed payload instead of silently adopting it. Replaying the
same task requires its manifest to agree with its claim. Both kinds of collision
return a permanent `FileConflictError` with the colliding path and, when claimed,
the owner's hash. Snapshots expose the conflict path and whether the file is
unowned when metadata arrives after admission.
Unowned conflicts also record the physical directory reached at admission.
On explicit user confirmation, recovery resolves the configured directory
again, checks that it still denotes the confirmed directory, checks competing
ownership claims through their physical directories under the ownership lock,
and deletes only the conflicting file before retrying the original download.
This also supports a configured directory reached through a symlink or Windows
junction. Late metadata conflicts expose the same physical directory in the
snapshot and require the current task's path and folder to match before
deletion and resumption.

Path safety is enforced per component, not per path:

- `safeComponent` rejects an empty component, `.`, `..`, anything containing
  `/ \ : \x00 < > " | ? *`, a name with a trailing dot or space, and the Windows
  reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `COM0`–`COM9`, `LPT0`–`LPT9`).
- The root is an `os.Root`, opened once per torrent. Every file operation goes
  through it, so a symlink or a crafted path cannot escape the task folder.
- Two files whose paths differ only by case are rejected as colliding, because
  they would be one file on Windows and macOS.
- Payload access refuses reparse points and multiply linked files, including
  aliases that would otherwise remain inside the shared root.

An existing file is accepted only if it is a regular file no larger than the
torrent says. A bigger or non-regular file is an error, not a truncation — the
alternative is silently destroying a file the user put there.

## Piece writes and completion

`diskPiece.transfer` locates the starting file extent with binary search
($O(\log F)$) and maps a piece-relative offset onto the torrent's file extents.
A write that would extend past the piece's length is `io.ErrShortWrite`; a read
that hits the end is `io.EOF`.

Each `diskTorrent` maintains a reference-counted LRU file handle pool with
16 cached handles by default. A download with a larger write working set can
reserve space for up to 128 cached handles, limited by its file count. All
torrents in one engine share a budget of 336 extra cache slots. Reservations
return to the engine once the pool drops back to 16 open handles or fewer.
Read-only access does not reserve extra slots. In-flight opens and handles
used by active I/O can temporarily exceed the cache target. The sample tick
evicts handles after 5 seconds of idle time outside `e.mu`.
Every cache miss — first access, upgrade
from read-only to read-write, or reopen after eviction/release — runs the full
`openPayload` path validation (`checkPath` case-collision and reparse-point
checks, `root.Lstat`, `os.Root.OpenFile`, and `singleLink`). Cache hits reuse
the verified `*os.File` directly via `ReadAt` / `WriteAt` / `Sync`.

Handle release is deterministic so Windows file deletion and playback never hit
sharing violations:

- Moving a task to `transferSeeding` or listing playable files releases any
  cached writable (`O_RDWR`) handles (`releaseWriters` / `CloseWriters`),
  leaving seeding reads on `O_RDONLY` handles that age out when idle.
- Moving a task to `transferWaiting` releases all cached handles
  (`releaseFiles`).
- Detaching a task (`Pause`, `Stop`, `Remove`, auto-stop, error, conflict
  recovery, or `Engine.Close`) calls `diskTorrent.Close()`, which waits for all
  in-flight opens and I/O references to finish and close every `*os.File` before
  closing `os.Root`.

`MarkComplete` is ordered deliberately: for every file the piece touches (found
with the same binary search), it ensures every completed `WriteAt` on that file
has been flushed by `f.Sync()` through the pooled writable handle **before**
recording the completion checkpoint. Per-file write/sync sequence numbers
coalesce concurrent `MarkComplete` syncs and avoid redundant `Sync()` calls on
already-synced unmodified files during re-verification, while preserving the
strict happens-before invariant that completion is never persisted before the
piece's bytes are synced to disk.

Every storage error is stored into an `atomic.Pointer[taskFailure]` on the
torrent, so a failure raised inside the torrent library's goroutines still
reaches the engine's task state instead of being logged and dropped.

## Transfer policy

`policyState` tracks downloaded bytes, uploaded bytes and seeding time, and
`observe` is fed one sample per progress tick.

Seeding time only advances when the previous and current samples are both
eligible and the wall-clock gap between them is at most 3 seconds. A missed
sample means the machine was asleep or the process was busy, and continuity
cannot be assumed — so the seeding clock does not advance across the gap.

`reached` stops the task when either:

- seeding time has reached `seedTarget` (one hour), or
- uploaded bytes have reached the download size.

`UploadedBytes` is compared against the downloaded byte count, and against the
torrent's size when the download count is zero. The zero case is for a task
whose files were imported rather than downloaded: without it the target would be
zero and the task would stop immediately.

`counterDelta` treats a counter that went backwards as a reset and counts from
the current value, which is what the torrent library does after a restart.

## The shared upload limit

All tasks share one upload limit, set from `Settings.UploadLimitBytes` and
defaulted to 1 MiB/s. The UI labels it `MiB/s`; transfer speeds use binary
units, while file and resource sizes use decimal units. The limit is shared
rather than per-task, so starting a second task does not double the total
upload.

HTTP trackers, webseeds and torrent metadata fetches go through the proxy
chosen in settings (`internal/proxy`); peer connections stay direct.

Uploading starts during the download, not after it. `Config.UploadLimit` of zero
means the 1 MiB/s default, and a negative value means no limit. At runtime
`SetUploadLimit(0)` sets the upload budget to zero and a negative value removes
the limit.

The limiter's burst is 32 KiB. A chunk already admitted or reserved before a
budget change can still go out, so lowering the limit is not instantaneous.
Pause, stop and `Close` drop the connection rather than throttling it, which is
what actually stops a task's payload.

## Network and sleep

The torrent dependency is pinned to upstream commit `70072f1a7460` rather than
v1.61.0. It includes the message-writer wakeup fix
([#1078](https://github.com/anacrolix/torrent/pull/1078)) and keepalive timer
rearming fix ([#1071](https://github.com/anacrolix/torrent/pull/1071)). Without
them, a request-update or upload-limiter wakeup can be lost while the writer
fills its buffer, leaving an otherwise connected peer idle. The upstream tests
`TestMsgWriterBroadcastDuringFillWakesWriter` and
`TestMsgWriterKeepAliveTimerRearmed` exercise these windows directly.

`scripts/check-torrent.ps1` also runs Dipper's own writer regressions from
`internal/downloader/testdata/msg_writer_regression_test.go` inside an isolated
copy of the pinned dependency. This is a separate CI step on all three platforms:
`go test ./...` does not run a dependency's private tests. The checks inject a
broadcast during buffer fill and expire an idle keepalive using `synctest`, so
they need no real-time deadline. Dependencies are prepared before the test phase,
which runs offline, and the module cache is never edited. To reproduce acceptance:

```powershell
./scripts/check-torrent.ps1
./scripts/check-torrent.ps1 -ModuleVersion v1.61.0 -Expect fail
```

Both regressions must fail on behavioral assertions against v1.61.0 and pass
against the pin; the script uses `redcheck` to reject compile errors, skips,
panics, timeouts, or a missing regression.

Seeding time must not count time the machine was asleep or offline, so
eligibility is decided per platform:

- **Windows** asks `GetNetworkConnectivityHint` for an internet hint, and uses
  `QueryUnbiasedInterruptTime` for a clock that excludes sleep.
- **Linux and macOS** check for an up, running, non-loopback interface with a
  usable unicast address. That only shows the interface is available; it cannot
  prove the internet is reachable.

The host application passes MyGo Power's suspend and resume events to
`SetSuspended(bool)`, and may pass authoritative system network events to
`SetNetworkAvailable(bool)` to override the automatic detection. Either call
resets eligibility for the timing calculation. Neither changes the user's
persisted intent.

The seeding-time stop target is `policyState.SeedTarget`: a positive duration,
`-1` to seed without a time limit (the ratio target still applies), and zero
or any other negative value for the default one hour. The host passes the
setting at construction (`Config.SeedTarget`) and may change it at runtime with
`SetSeedTarget`; the change applies to running and future tasks — including
restoring the default over a previously customized target — and the sampler
reapplies the engine setting on every sample, so a checkpoint restored with a
custom target returns to the default when the engine reopens without one.
The change is persisted in the checkpoint.

## Tests

Tests bind everything to `127.0.0.1` and turn off DHT, trackers, PEX, uTP,
webseed and UPnP. A seed is generated by the test itself and handed to the engine
over a real BT connection from an in-memory seed, which is how multi-file,
subtitle and empty-file SHA-256 checks are exercised. The one-hour policy is
checked against a virtual clock rather than by waiting.

A test client's config starts from `NewDefaultClientConfig`, never from
`torrent.TestingConfig`. `TestingConfig` sets `MaxAllocPeerRequestDataPerConn`
to 5 bytes, below the peer chunk size the buffer must hold, so transfers never
start; the failure surfaces as a timeout that reads like an engine defect.
`localConfig` is the only place the test client's settings are turned off, and
it does not touch that field.

The independent consumer in the upload-ratio test explicitly uses `NewMMap`
storage. Its torrent mappings close with the client, then its piece completion
database closes before the temporary directory is removed. The library's
default `NewFile` storage retains mappings of incomplete `.part` files after
closing, which prevents cleanup on Windows if the ratio stop interrupts the
consumer before it completes a piece. `TestConsumerStorageCloseReleasesIncompleteFiles`
reproduces that partial write directly and requires immediate directory removal
after closing, without depending on network timing or retries.

`pipeline_test.go` additionally wires the real chain together: a real
`core.SQLite` database, the adapter and the engine, covering selecting a release
from history, a real download, RSS deduplication, a core/engine restart, and a
cancelled release staying `skipped`.

Not covered: a real public BT swarm, the machine actually suspending, and any
non-Windows host.

Points a change is expected to prove:

- A path component that is `..`, absolute, or a Windows device name is refused.
- Two paths differing only by case are refused.
- `MarkComplete` syncs before the checkpoint (assert the order, not just the
  outcome).
- A sample gap over 3 seconds does not advance seeding time.
- A task with zero downloaded bytes still reaches its target when the import size
  is known.
- A mid-download manual stop halts the payload and keeps the verified pieces;
  a resume finishes the download.
- Removing a task leaves it out of the active checkpoint and deletes only its
  claimed files and metadata; cleanup survives a restart and the same hash can
  be submitted again and re-verifies.
- The upload limit is shared across two concurrent tasks.
- A v2-only torrent is refused.
- Nested task folders and a content folder inside the state directory are
  refused; exact shared folders still require disjoint file claims.

## Invariants a change must preserve

- Every filesystem access under a task goes through its `os.Root`.
- Completion is recorded only after the bytes are synced.
- Seeding time never advances across a sampling gap.
- `Ensure` stays idempotent by hash and durable before it returns nil.
- A storage error reaches the task state, never only the log.
