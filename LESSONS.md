<!-- reviewed-through: 5ebae8f (2026-12-19 21:48 +0800) -->
# Lessons from merged work

Each day the commits since the `reviewed-through` mark above are reviewed:
what had to be fixed again, what should not have merged, and what was
verified too thinly. What we learn is kept here. Read this before changing
code. A review ends by moving the mark to the last commit it read, lessons
or not.

A lesson is a rule, then why, then the evidence (a commit or an issue). The
`Seen` count records the days a review found it.

**A lesson seen on three or more separate days moves into
[docs/code-standards.md](docs/code-standards.md)**, from experience into a hard
rule that every review checks. Leave a line under "Moved to the code standards"
once it moves.

## The shape of one lesson

```
**<one-line rule>**
- <which commit or issue it came from, and what went wrong>
- <the commit that fixed it>
- Done right: <a good example, optional>
- Seen N× (YYYY-MM-DD, YYYY-MM-DD).
```

## Current lessons

**Moving a block of statements reviews every line in it.**
- 36047a9 moved the `newState` wiring in `cmd/dipper/main.go` below the engine setup and dropped `s.Engine = engine` in the move; loading saved settings then dereferenced a nil engine applying the upload limit and the desktop exited before creating its window. The commit body listed native GUI runs under Not run.
- Fixed in cfd4a45: the wiring lives in `newAppState`, guarded by `TestStartupStateHasDownloader`.
- Seen 1× (2026-10-25).

**Path identity compares canonical forms on both sides, under the lock.**
- `TestConcurrentEnsureAndClose` failed only on the windows-latest and macos-latest runners ("task ID already belongs to a different folder"): admission stored the task folder after `EvalSymlinks`, while a replay reaching `Ensure` before the folder exists carried the unresolved alias (`RUNNER~1`, `/var` → `/private/var`). A dev machine's temp dir has no alias, so the suite could not catch it locally.
- Fixed in e961aa1: `Ensure` canonicalizes under the lock before the replay check; `TestEnsureReplayThroughFolderAlias` reproduces the window and skips where the platform offers no alias.
- Seen 1× (2026-10-25).

**An icon change lists all three Windows surfaces: in-app assets, the runtime tray icon, and the exe's embedded resource.**
- ef6aeb6 ("show the bird logo across the app") swapped the window icon and shipped one tray cut — ink on a dark taskbar — while the executables carried no icon resource at all, leaving the taskbar and Explorer blank before a window set its own.
- Fixed in 4748c53: a dark-bar cut that follows the taskbar's mode with a stable tray ID, and `gen.go` writes a `.syso` for amd64 and arm64.
- Seen 1× (2026-10-25).

**A test of a built artifact walks the structure the real consumer walks.**
- The first cut of 4748c53 passed `TestWindowsSysoEmbedsAppIcon` while `saveSyso` wrote every resource directory one level too low: scanning for the PNG bytes passed on a corrupt container, and Windows found neither RT_ICON nor RT_GROUP_ICON (`PrivateExtractIconsW` returned error 1813).
- The follow-up commit in the same PR fixed `saveSyso` and rewrote the test to walk the resource tree (root → type → id → language → data entry), verified with `PrivateExtractIconsW` at 16/32/48/256 px.
- Seen 1× (2026-10-25).

**An exit path enumerates its vetoes: every refusal restores a visible state.**
- 6f53162 preserved the window when shell registration or settings persistence failed, but a preferences save failure during a tray quit silently left the app hidden in the tray — the one veto the first cut did not list.
- Fixed in d2c588f in the same PR: `exitApp` save failures route through `Update` to restore, focus and repaint the window, and the same recovery serves application quit events; `TestWindowTrayQuitSaveFailureRestoresWindowAndRepaints` covers it.
- Seen 1× (2026-10-25).

**What the build depends on at checkout is committed to the repo, not left to the machine.**
- The Formatting step failed on windows-latest: the runner's autocrlf checkout turned every `.go` file CRLF and `gofmt -l cmd internal` listed 44 files, while the Windows dev machine's working tree stayed LF and the same check passed locally.
- Fixed in 51e03a5: `.gitattributes` pins text files to LF and marks the image assets binary.
- Recurred in v0.1.8 release packaging: `scripts/package.ps1` invoked `go run github.com/egoist/mygo/cmd/mygo` without tracking the packaging tool's transitive dependencies in `go.mod`/`go.sum`. Fixed in 95e9bb5: declare `tool github.com/egoist/mygo/cmd/mygo`, switch to `go tool mygo`, and run `GOFLAGS=-mod=readonly go tool mygo --help` in `.github/workflows/check.yml`.
- Seen 2× (2026-10-25, 2026-12-05).

**A multi-phase wait gives each phase its own budget.**
- `TestRealMagnetPauseRestoreAndManualStop` failed on windows-latest: the shared 30 s `waitFor` spent itself on the loopback handshake and the magnet metadata exchange (piece-verification warnings landed 4 ms past the deadline), so the payload phase never began; two more waits had the same exposure.
- Fixed in abe4b87: `waitFor` takes its budget — 60 s for metadata, 30 s for payload — so a recurrence names the phase it died in.
- Seen 1× (2026-10-25).

**A library client in a test owns what it holds open, past its own Close.**
- `TestRealUploadRatioStopsAndCloseStopsPayload` failed on windows-latest only (PR #6, 2e68af2, and again inside PR #4): the consuming client's default file storage caches an mmap per written `.part` file and never unmaps it when the torrent drops, so `t.TempDir` cleanup hit a sharing violation on the still-open handle. Linux and macOS unlink mapped files, and the same commit passed a second Windows run — the red was mid-download timing.
- Fixed independently twice: PR #4 (e585b96) moved the consumer to per-torrent `NewMMap` storage whose mappings close with the client, plus a deterministic regression; PR #6 reproduced the leak deterministically on Windows first (close mid-download, then `RemoveAll` fails) per the inject-the-delay rule. The merge keeps PR #4's storage — the rule is the same either way.
- Seen 1× (2026-10-25).

**A destructive action coordinates with work in flight before forgetting state.**
- b26ce9b's DeleteTask dropped the outbox record while an admission could still be inside `Ensure` outside every lock: the transfer then admitted into the engine after the delete reported success, invisible to the UI because core no longer listed it. Reproduced by holding the torrent HTTP response during a retry and deleting mid-fetch.
- Fixed in the night-audit worktree: `RemoveTask` cancels per-hash admissions, waits on the delivery channel, and only then finalizes records; the GUI calls it instead of sequencing engine and core calls itself.
- Seen 1× (2026-10-29).

**A promised retry keeps its own durable intent, not a subscription's.**
- Deleting and re-downloading a task whose subscription was cancelled (f49ed62 kept accepted records on purpose) deleted the files and the record, returned success, and nothing could resubmit: ResetTask only turned surviving subscription items pending. The user's explicit intent was lost with no error.
- Fixed in the night-audit worktree: the saved task becomes an independent intent that preserves source and folder; flush submits it without a subscription, across restarts. `TestResetAfterUnsubscribeRedownloadsIndependently` and `TestUIRedownloadAfterUnsubscribeKeepsOriginalDestination` fail on the old code (REAL RED: "independent intent was not resubmitted: calls=1").
- Seen 1× (2026-10-29).

**A committed removal reports cleanup failure without undoing the commit.**
- Engine.Remove deleted the durable checkpoint first, so a later file-deletion failure returned an error after the task was already forgotten. The GUI treated any error as "nothing happened" and kept core's record, so the next restart replayed a transfer whose folder was already gone.
- Fixed in the night-audit worktree: post-commit cleanup failures return `ErrRemoveCleanup` (deterministic regressions in `internal/downloader/removal_error_test.go`), and the removal caller finalizes core's records while surfacing the warning.
- Seen 1× (2026-10-29).

**A control's rendered label is not its behavior; click it in a test.**
- 36dde46 kept a 继续 label on stopped tasks, but pauseDownload only checked `Paused`, so the first click paused the stopped task and a second was needed. `TestUIDownloadsOfferOneTransferActionPerState` asserted visibility only and stayed green through the bug.
- Fixed in the night-audit worktree: the condition resumes paused-or-stopped, and `TestUIDownloadTransferActionChangesIntentOnce` renders the card, clicks once against a scripted engine, and asserts the command and projected flags.
- Seen 1× (2026-10-29).

**A cleanup collects the directories a claim names, not the files that survived.**
- 48389c8's `ownership.remove` walked a file's parent directories only after the file opened, so a payload the user had already deleted skipped its directories; deleting a non-shared task then left `season/Subs` behind, the folder removal failed with ENOTEMPTY after the claim was released, and the journal entry could never finish — every later `Ensure` answered `finish earlier removal`, across restarts.
- Fixed in the night-audit worktree: the directory walk runs before the existence check; `TestNonSharedRemovalAfterDeletedPayloadLeavesNoJournal` fails on the old code (REAL RED: "removal after a deleted payload file = download task removed but cleanup failed ... The directory is not empty.").
- Seen 1× (2026-11-08).

**A batch action is offered only when the predicate that schedules its work matches.**
- a12744f rendered 重试检查 for any `sub.CheckFailed` while `retryFailedChecks` schedules only failed follows that are not paused: with every failed follow paused the button was enabled and did nothing — no busy state, no notice, no error, and `core`'s `Check` returns nil for a paused follow anyway.
- Fixed in the night-audit worktree: one `retryableChecks` helper feeds both the button and the batch; `TestUIFollowingHidesRetryWhenOnlyPausedFollowsFailed` fails on the old render (REAL RED: "batch retry offered for follows it would skip").
- Recurred in f850b19: My Follows offered 全部标为已看 calling `markAllWatched("")`, which iterated over all `s.Downloads` and silently marked retained unsubscribed tasks watched even though the page shows only current subscriptions. Fixed in dff07a3 by scoping `markAllWatched("")` to `s.Subscriptions` (`TestFollowsMarkAllWatchedSkipsUnsubscribedDownloads`).
- Done right: the per-follow inline action in `library_hero.go` already consulted `Paused` (`Disabled(sub.Paused || s.Busy)`).
- Seen 2× (2026-11-08, 2026-12-05).

**A removal's finalize and an intent serialize on one slot, and an intent is never dropped silently.**
- 29f1207 coordinated removal with admissions, but a re-download recorded while `RemoveTask` was between its tombstone and its finalize was still swept: `enqueue` returned nil for any hash with `removing[hash] > 0`, so the intent vanished without an error, and the finalize then marked the item skipped with 已删除下载任务. A failed removal had the same window: recovery finished the tombstone after an explicit re-download had already been accepted.
- Fixed in the night-audit worktree: every path that records or forgets a task holds the delivery slot across its transaction (`acquireDelivery`), the finalize re-reads its record under that slot (`recoverRemoval`), `supersedeTombstone` clears a stale failed tombstone when an explicit intent is recorded, and `enqueue`'s removing guard is gone. `TestRedownloadDuringRemovalKeepsIntent` fails on the old code (REAL RED: "the removal swept up the re-download: status = \"skipped\" reason = \"已删除下载任务\""); `TestRedownloadAfterFailedRemovalSupersedesTombstone` fails too (REAL RED: "the re-download was not submitted: ensures = 1").
- Seen 1× (2026-11-08).

**A retry that rewrites its own deadline at the base delay never escalates.**
- f05547b's `recoverRemovals` stored `NextRetry = now + backoff(Attempts+1)` and never incremented `Attempts`, so a removal that kept failing (a locked folder) retried at the base interval forever and hammered the downloader instead of backing off.
- Fixed in the night-audit worktree: the attempt count increments before the delay is computed. `TestRecoveryEscalatesRemovalBackoff` fails on the old code (REAL RED: "removal retry did not back off: first delay = 2m0s, second delay = 2m0s").
- Seen 1× (2026-11-08).

**A control that writes its bound value before OnChange must compare against live state, not the bound field.**
- 720fd8a's settings selector wrote the picked label into `SourceRoute` before calling `switchSourceRoute`, whose first check was `label == s.SourceRoute`; the check was therefore always true and picking a route never switched anything. `TestSourceRouteSwitchTestsThenSaves` calls the handler directly with an older bound value, so it stayed green.
- Fixed in the night-audit worktree: the no-op check compares the target origin with `s.Source.Origin()`, and the rollback label is derived from that origin. `TestUISettingsSelectSwitchesRoute` clicks both labels and fails on the old code (REAL RED: "choosing \"线路二 · 测试\" left the origin at ...").
- Seen 1× (2026-11-08).

**An alternative after an ASCII `\b` cannot match CJK; write the boundary the alphabet actually has.**
- bb24820 put 简/繁/外挂/内嵌/内封 into `flagsPattern` under `\b`, but Go's `\b` is an ASCII word boundary, so those alternatives were dead; a flag standing alone ("[1080P][内封][MKV]", "[中日外挂]") lost its label even though the captured testdata contains both forms.
- Fixed in the night-audit worktree: a separate pattern bounds CJK flags with `(?:^|[^一-鿿])`. `TestReleaseTagsRecognizeCommonLabels` fails on the old code (REAL RED: "\"[组] 剧名 [1080P][内封][MKV]\": got [1080p mkv], want [1080p mkv 内封]").
- Seen 1× (2026-11-08).

**Check a strict field parser against captured pages with real formatting variants.**
- The detail table for Mikan 4071 included `1,017.6 MB`. The size parser rejected the separator, so one row made the whole detail unavailable, including the synopsis and subtitle groups.
- fc0a988 accepts valid three-digit grouping, keeps rejecting malformed grouping, and adds the captured page as a regression fixture.
- Seen 1× (2026-11-20).

**Define the image layout against both the source asset and the rendered frame.**
- 9b019a4 fit the complete decoded image inside a shared frame with neutral margins. That still allowed upstream thumbnails to omit artwork edges and the shared frame to add empty space around differently shaped covers.
- 2aee3cf fetches and caches original artwork, sizes browse and following covers by natural aspect ratio, and covers artwork edges and cached thumbnails in regression tests.
- Seen 1× (2026-11-20).

**Wait for the operation's completion state before asserting its effects.**
- The interrupted removal and redownload tests polled downloader call counts before checking stored records. A count could change before startup recovery had finished writing those records, so a correct recovery could fail the test.
- 334c6bb waits for startup work to finish in both tests with the scheduler disabled, then checks the counts and the committed state.
- Recurred in `TestUIBatchRemoveDownloadGroup` from 64fe748: a notification callback could run between the two UI updates the test awaited, leaving the deletion's notice and error empty when asserted. Fixed in 79a52ac: require `Busy` at the start, drain updates until it clears, control the notification timer, and inject a completion notification before confirming deletion. The old wait produced a real red, and the fix passed 20 race-detector runs.
- Seen 2× (2026-11-20, 2026-12-19).

**Classify permanent conflicts separately from transient failures so retry loops terminate.**
- Before 7722587, `ownership.conflicts` returned a plain error when a second task collided with an existing file claim; `core.flush` treated every submit error as transient, kept the duplicate `ItemPending`, and retried it on backoff indefinitely.
- Fixed in 7722587: return a typed `FileConflictError` (`Permanent() == true`) so `core.flush` marks the duplicate `ItemSkipped` and `Read`, clears `NextRetry`, and leaves the owner's file intact (`TestPermanentFileConflictSkipsDuplicateWithoutRetry`).
- Seen 1× (2026-12-05).

**Multi-value token extractors consume matched spans so specific aliases do not also match substrings.**
- 380fbff tested every regex in `releaseAudio` independently against the unmodified title, so `E-AC3`, `E-AC-3`, and `DD+2.0` matched both `EAC3` and `AC3` at `-`/`+` word boundaries and labeled single-track releases `EAC3+AC3`; `releaseCollection` also missed `EP`-prefixed ranges (`EP01~EP10`) present in the corpus fixture.
- Fixed in f8bc473: `releaseAudioValue` removes matched spans before testing subsequent patterns, and `releasePrefixedEpisodeRange` handles `EP`-prefixed ranges (`TestReleaseVersionAudioAliases`, `TestReleaseVersionEpisodePrefixedCollections`).
- Seen 1× (2026-12-05).

**A cache's reload gate reflects whether the required data has actually been loaded.**
- 3803c96 added a per-origin `detailCache` cleared on source-route switch, while `openBrowseDetail` still gated `loadBrowseSummary` on `anime.Summary == ""`. Because `KnownAnime` retained synopses across route switches, reopening a poster skipped the reload and left subtitle groups permanently unloaded with no retry button.
- Fixed in da856f0: trigger `loadBrowseSummary` on every `detailCache` miss, keep the retained synopsis visible while reloading, and show loading and retry states for subtitle groups (`TestUIBrowseDetailReloadsAfterCacheInvalidation`).
- Recurred in c38456a: startup `setCatalog` recorded the current season and populated the directory/origin fields that also gated disk loading, so global search skipped the persisted historical seasons on restart. Fixed in dbb4006: track whether the historical cache was loaded explicitly and merge the in-memory seasons over the disk entries (`TestStartupSetCatalogPreservesHistoricalSeasonsInLocalSearch`).
- Seen 2× (2026-12-05, 2026-12-19).

**Fence third-party background work on your own canceled context; `Close()` may not stop it.**
- `anacrolix/torrent`'s `regularTrackerAnnounceDispatcher` keeps running after `Client.Close()`, and after a dropped torrent finishes a stopped announce, `nextAnnounceEvent` returns `(None, zero time)` which the dispatcher treats as overdue until GC collects the torrent. Under `-race`, `TestTrackerRestartStopsHTTPAnnouncesToDisabledAddress` caught a stray announce from the closed first engine after restart.
- Fixed in 6cf439d: reject outbound HTTP tracker requests in `HttpRequestDirector` once `Engine.Close` cancels `e.ctx`, isolate post-restart test assertions by `peer_id`, and add `TestCloseStopsSubsequentHTTPTrackerAnnounces`. Follow-up b437d60 deferred `engine.Close()` immediately after `newEngine` so early test failures do not leak the engine past `server.Close()`.
- Seen 1× (2026-12-05).

**Shutdown flushes stateful producers before canceling the context or closing the store they write to.**
- f850b19 canceled the application context and closed `core` in `OnBeforeQuit`, while flushing active `mpv`/`IINA` playback progress and canceling notification timers later in `OnWillQuit`. Unthrottled playback positions on app quit tried to persist against a canceled context and closed database.
- Fixed in 214b93f: `shutdownApp` flushes active players and cancels notification timers before `cancel()`, `kernel.Close()`, and `engine.Close()`, guarded by `TestShutdownFlushesActivePlayerBeforeCancellingCore`.
- Seen 1× (2026-12-05).

**One entity shared across surfaces uses one identity key and updates atomically from every write path.**
- f850b19 read and wrote watch progress under the task key (`""`) from the episode row and under a relative file key from the files dialog, splitting resume state across three follow-up commits in PR #156: 214b93f unified single-video tasks onto the task key; 773bfe2 shared the primary video file key for multi-video tasks and passed `folder` explicitly instead of reading UI state from background IPC goroutines; a418a24 added `core.SetWatchedTargets` so single and batch watched toggles atomically update both task summary and primary file records, and guarded replay resume against task `Watched` state.
- Covered by `TestSingleFileResumeSharedBetweenEpisodeRowAndFilesDialog` and `TestMultiVideoPrimaryFileResumeSharedBetweenRowAndFilesDialog`.
- Seen 1× (2026-12-05).

**A transient error on a completed item does not erase its completion history.**
- f850b19's `observeDownloadCompletions` overwrote `knownCompletion[id]` with `d.isCompleted()`, which turns false while `d.Failed` is true. A transient error (such as a checkpoint write failure) on an already-completed download cleared its history, so clearing the error re-fired a completion desktop notification for an old episode.
- Fixed in dff07a3: reset `knownCompletion` only when a task genuinely restarts downloading (`Progress < 1 && !Failed`) and seed startup completion from `Progress >= 1 || !CompletedAt.IsZero()` (`TestTransientDownloadErrorDoesNotReannounceCompletedEpisodes`).
- Seen 1× (2026-12-05).

**Cancel-on-close around async OS I/O re-checks the closed flag after submission.**
- b86e292 added overlapped `ReadFile`/`WriteFile` in `windowsPipeConn`, where `Close()` called `CancelIoEx(h, nil)` and waited for `inflight` to reach zero. If `Close()` ran `CancelIoEx` between `acquire()` and `ReadFile`/`WriteFile`, the newly submitted I/O missed cancellation and hung indefinitely while `Close()` waited on `inflight`.
- Fixed in 648c7ed (PR #160): create the event before `acquire()`, re-check `isClosed()` whenever `ReadFile`/`WriteFile` returns `ERROR_IO_PENDING`, and issue `CancelIoEx(h, &ov)` before `GetOverlappedResult` (`TestWindowsNamedPipeCloseBeforeReadSubmissionCancelsPromptly`). Follow-up b0d7421 guarded the test's timeout cleanup from draining channels already received by the select loop.
- Seen 1× (2026-12-05).

**A single-row control enforces that layout across fractional measurements.**
- d5ba1cb put `Wrap()` on the new animated segmented tracks. A two-digit unread count measured 66.77 DIP and wrapped the second segment below the first even at the ordinary window size.
- Fixed in 53c9762: use `Shrink(0)` on the gliding track and `FillWidth()` on the suggested-word track. `TestUIFollowingFilterStaysSingleRowAcrossCountsAndScales` exercises four counts, three window/text-scale combinations, and 1×, 1.25× and 1.5× DPI.
- Seen 1× (2026-12-19).

**Captured images, their destination rectangles and their clips use explicit coordinate spaces.**
- The elastic indicator offset inside offscreen effect layers was corrected in 0260c2c by deriving its local target from both elements' `LayoutBounds()`. 8e9f059 also corrected window-space clipping of resource list captures.
- a20d0b4 fixed another conversion in `browseImagePart.retain`: a crop copied into a crop-sized canvas must reset its source pixel origin to zero (`TestUILibraryCoverFlightPreservesLoadingPlaceholder`).
- After the MyGo upgrade, 24d4eab converted window-space list snapshots and clips into painter-local coordinates consistently, preserving the ancestor's subpixel transform. Removing this conversion made `TestUIResourceAndTrackerContinuity` fail with 1,446 changed pixels.
- Seen 1× (2026-12-19).

**Test an animated handoff while its content, input and direction can still change.**
- 9b27289 passed its initial grid reflow checks, but the follow-up bd7ed80 found a cross-row frame with a missing cover and lost pointer targets. It splits the moving card across row edges, resumes from the painted frame, and retains the original targets for surviving actions (`TestUIBrowseCrossRowPosterStaysVisible`, `TestUIFollowingReflowKeepsOriginalNewResourcesTarget`, `TestUIBrowseReflowKeepsOriginalPointerTarget`).
- 27c4aca replaced the Following-to-library cover handoff with one retained cover through late artwork arrival and reversal. `TestUIEpisodeLibraryFlightKeepsOneCoverWhenArtworkRefreshes` caught the earlier handoff and a broken reversal. `TestUIEpisodeLibraryFlightSettlesImmediatelyOnResize` caught a duplicate exit cover.
- Seen 1× (2026-12-19).

**A visual test isolates the target pixels from its neighbors and checks the intended geometry.**
- Under Linux Pango metrics, the tracker pagination test's padded title probe reached an adjacent action button. Its border shifted the measured center by 27 px, obscuring an actual 11 px slide, after the MyGo upgrade in 24d4eab.
- Fixed in 4d9dc6f: sample the row's specific action button with zero horizontal padding, and also check the title's intermediate and settled bounds in both directions. `TestUITrackerDialogContinuityNavigationEditorsAndPagination` produced a real red with the slide direction forced to zero.
- Seen 1× (2026-12-19).

**Canceling a request clears the state that would present it as a completed result.**
- c38456a canceled global search on closing the popup and rejected stale callbacks by revision, but retained the active query while clearing `GlobalSearchLoading`. Reopening then displayed the canceled search as having found zero results.
- Fixed in d82aa0f: clear the active query, remote results, error and cache flag when dismissing in-flight work. `TestUIGlobalSearchCancelWhileLoadingDoesNotShowFakeEmptyOnReopen` holds a local HTTP request, dismisses the popup, drains the canceled callback and reopens it.
- Seen 1× (2026-12-19).

**Merging a partial record preserves the known value of each omitted field.**
- c38456a merged search records without accounting for their missing broadcast weekday. Materializing a search result could replace a known day with `-1`, while substituting a missing map entry's zero value as the fallback would invent Sunday.
- Fixed in d82aa0f: `mergeKnownAnime` takes both the previous record and whether it exists, preserving a known day when the incoming day is unknown. `TestGlobalSearchMaterializePreservesKnownWeekday` checks both a known anime and one absent from the map.
- Seen 1× (2026-12-19).

**Artwork priority follows the viewport, and obsolete work yields capacity to visible items.**
- c38456a registered every global search result thumbnail as featured, so a broad query could pin offscreen artwork ahead of the visible rows. 528ceba switched them to viewport demand and reserved featured priority for the selected preview (`TestUIGlobalSearchResultCoversUseViewportDemand`).
- 44b7a4f further separated cache probes from network admission, prevented queued requests from overfilling admission capacity, and canceled obsolete cache probes before decoding. Its regression checks cover a visible miss waiting for an unrelated probe, an exceeded admission limit, and a canceled probe taking a decode slot.
- Seen 1× (2026-12-19).

**A retained loading transition has its own deadline independent of the request.**
- The season-change motion in PR #169 held the outgoing non-interactive poster grid until the replacement arrived. With a slow catalog response, the grid could remain indefinitely. An isolated Windows run with a 20 s loopback delay exercised navigation and repeated season changes.
- Fixed in 44b7a4f: show a visited season from memory immediately, release the outgoing grid after at most 350 ms when waiting for a new season, and keep the loading view navigable. `TestUISlowSeasonLoadReleasesOutgoingGrid` and `TestUISlowSeasonLoadDoesNotHoldExitingGridAgain` caught both the indefinite hold and a subsequent change bringing that grid back.
- Seen 1× (2026-12-19).

**A large-list performance check measures work as the data grows and rechecks behavior.**
- Following rebuilt its watch summaries by repeatedly scanning downloads, and episode comparison counted alternatives by scanning resources for every row. 9026937 aggregates them once per rebuild. The old comparison more than tripled frame allocations when the input doubled (`TestUIVersionComparisonRebuildAllocationsScaleWithList`); the follow summary regression also checks live updates, failed tasks and saved fallback counts.
- d8141d9 eliminated repeated idle snapshots and periodic checkpoint writes, indexed resource lookups and virtualized history and search. Its regression tests cover committed revisions, changed transfers, unchanged checkpoints, cache invalidation, navigation to the last history record and keyboard selection of offscreen search results. Its large fixtures included 5,760 tasks and 800 search results.
- Done right: these commits recorded synthetic benchmark sizes and limits separately from native Windows acceptance, and compared resting fixture renders while optimizing the existing interactions.
- Seen 1× (2026-12-19).

**A dependency upgrade is verified against the source it will actually integrate with.**
- PR #166's MyGo dependency checks predated the large motion change in PR #169. When both changes met in 24d4eab, MyGo v0.11.1 changed the interaction between painter transforms and retained list images, and changed focus behavior when clicking non-focusable modal chrome.
- 24d4eab repaired the paint conversion (`TestUIResourceAndTrackerContinuity`) and made the outside-click test check menu dismissal on chrome and focus transfer to another focusable control (`TestUIRowActionMenuContinuity`). The follow-up 4d9dc6f fixed a Linux-specific visual probe. The combined change also ran the torrent writer regressions and the pinned packaging tool check.
- Seen 1× (2026-12-19).

**An expanded rendering suite is measured under race instrumentation on the runner that executes it.**
- The motion tests added in PR #169 increased the reported two-core Linux race run from about 6.5 minutes to 13–16 minutes. 7eea4d7, a20d0b4 and 464e024 reduced repeated blur, bitmap copying and font initialization by reusing capture layers and warm testers.
- 8ec926d increased the race timeout to 25 minutes, but the run on main and PR #171 still reached that limit. 6bcfdb5 raised the test timeout to 45 minutes and the job timeout to 55 minutes. The commit records the timeout on `window_ui_test.go` and reports zero detected races before termination.
- Seen 1× (2026-12-19).

## Review findings covered by existing standards

- 2026-12-19: PR #169 contains 16 UI change commits whose bodies lack recorded verification runs or results: 4272bdb, 4a51f30, 5a67612, 6cfbef6, e331d1b, a9e06b4, 6d4491d, a5928a7, 0260c2c, a5b7afa, 782d14f, a8f7fca, 636c432, 8e9f059, 7eea4d7 and 464e024. Their individual regression proof cannot be reconstructed from those bodies. Later commits contain verification records for overlapping behavior. The [Commits rule](docs/code-standards.md#commits) already requires recording the checks, real red and checks omitted with each change.

## Moved to the code standards

(None yet. Add a line here when a lesson is promoted.)
