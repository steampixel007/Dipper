# player

`internal/player` detects supported external media players (`mpv` on all
desktop platforms and `IINA`'s `iina-cli` on macOS) and tracks playback
progress over mpv's JSON IPC protocol so Dipper can resume mid-episode at
second precision and mark finished episodes watched automatically.

## Files

| File | Holds |
| --- | --- |
| `player.go` | Modes (`auto`, `mpv`, `system`), player detection, CLI argument builder with resume backtrack, watched thresholds, canonical path keys |
| `mpv.go` | `Session`, `Manager`, JSON IPC `observe_property` loop, async command writer, playlist population, file-switch flushing and auto-resume seeking, shutdown flush |
| `ipc_windows.go` | Windows candidate paths and full-duplex overlapped named-pipe (`\\.\pipe\dipper-mpv-*`) IPC dialer |
| `ipc_other.go` | macOS/Linux candidate paths and Unix-domain socket IPC dialer and cleanup |

## Behavior and invariants

- `ModeSystem` never selects an external IPC player; callers fall back to the
  OS default player and record episode-level watched state.
- An explicit custom path in `ModeMPV` that does not exist never silently falls
  back to a different auto-detected binary.
- Playback passes `--save-position-on-quit=no` so mpv's own `watch_later` state
  does not fight Dipper's `--start` seek target, and separates the video file
  with `--` so filenames starting with `-` are never parsed as flags.
- Once the initial file loads, Dipper clears mpv's global `start` option to
  `"none"` so later playlist items never inherit the initial episode's resume
  offset, and populates the ordered episode playlist over IPC (`loadfile ...
  append` plus `playlist-move` for episodes before the active one).
  For multi-entry playlists, the mpv launch disables `autoload.lua` for that
  session so it cannot also add neighboring files.
- Switching files inside the player (`end-file`, `start-file`, `path`,
  `working-directory`, `file-loaded`) flushes and resets the previous file's
  progress (marking `reason == "eof"` watched), attributes subsequent updates to
  the active file path, and automatically seeks switched episodes to their
  saved resume offset (with `ResumeBacktrackSec` rewind) without re-seeking the
  initial CLI file.
- Resuming mid-episode rewinds 3 seconds (`ResumeBacktrackSec`) for context;
  sessions closed before 5 seconds (`MinResumeSec`) do not save a resume point.
- When IPC switches to a known task, the UI reads that task's watch records
  for the resume offset. Resolving an unknown file reads the task list.
- Reaching 90% of duration, having at most 90 seconds left on episodes of at
  least 5 minutes, or observing `eof-reached` (or `end-file` with `reason ==
  "eof"`) marks the entry watched and clears the resume offset so replaying
  starts from 0:00.
- `null` `time-pos` and `path` events emitted while mpv unloads a file on close
  or switch never overwrite the last valid playback position or file path.
- `Manager.FlushAll` flushes in-memory progress during Dipper shutdown without
  terminating running player windows.

## Tests

`player_test.go` exercises argument building, detection precedence, IPC
handshake commands, throttled updates, `null`-on-quit protection, near-ending
watched transitions, sub-5-second noise suppression, IPC playlist ordering and
`start` reset, in-player episode switching with auto-resume and EOF isolation,
and direct `path` transitions over `net.Pipe()`. `ipc_windows_test.go` verifies
a real Windows overlapped named-pipe round trip and close-vs-submission
cancellation under `-race` without requiring `mpv` to be installed.
