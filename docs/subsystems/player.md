# player

`internal/player` detects supported external media players (`mpv` on all
desktop platforms and `IINA`'s `iina-cli` on macOS) and tracks playback
progress over mpv's JSON IPC protocol so Dipper can resume mid-episode at
second precision and mark finished episodes watched automatically.

## Files

| File | Holds |
| --- | --- |
| `player.go` | Modes (`auto`, `mpv`, `system`), player detection, CLI argument builder with resume backtrack, watched thresholds |
| `mpv.go` | `Session`, `Manager`, JSON IPC `observe_property` loop, throttled persistence callbacks, shutdown flush |
| `ipc_windows.go` | Windows candidate paths and named-pipe (`\\.\pipe\dipper-mpv-*`) IPC dialer |
| `ipc_other.go` | macOS/Linux candidate paths and Unix-domain socket IPC dialer and cleanup |

## Behavior and invariants

- `ModeSystem` never selects an external IPC player; callers fall back to the
  OS default player and record episode-level watched state.
- An explicit custom path in `ModeMPV` that does not exist never silently falls
  back to a different auto-detected binary.
- Playback passes `--save-position-on-quit=no` so mpv's own `watch_later` state
  does not fight Dipper's `--start` seek target, and separates the video file
  with `--` so filenames starting with `-` are never parsed as flags.
- Resuming mid-episode rewinds 3 seconds (`ResumeBacktrackSec`) for context;
  sessions closed before 5 seconds (`MinResumeSec`) do not save a resume point.
- Reaching 90% of duration, having at most 90 seconds left on episodes of at
  least 5 minutes, or observing `eof-reached` marks the entry watched and
  clears the resume offset so replaying starts from 0:00.
- `null` `time-pos` events emitted while mpv unloads a file on close never
  overwrite the last valid playback position.
- `Manager.FlushAll` flushes in-memory progress during Dipper shutdown without
  terminating running player windows.

## Tests

`player_test.go` exercises argument building, detection precedence, IPC
handshake commands, throttled updates, `null`-on-quit protection, near-ending
watched transitions, and sub-5-second noise suppression over `net.Pipe()`.
`ipc_windows_test.go` verifies a real Windows named-pipe round trip without
requiring `mpv` to be installed.
