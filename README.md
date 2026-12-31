<div align="center" style="text-align: center;">
  <img src="cmd/dipper/assets/dipper-icon.png" width="84" height="84" alt="Dipper app icon" style="display: block; margin: 0 auto;">
  <h1 align="center" style="text-align: center; border: none; margin: 12px 0 8px;">Dipper</h1>
  <p align="center" style="text-align: center;"><strong>Pick your anime once. Let Dipper handle the rest.</strong></p>
  <p align="center" style="text-align: center;">A quiet, native desktop app for browsing Mikan, auto-downloading new episodes, and picking up right where you left off.</p>
  <p align="center" style="text-align: center;"><strong>English</strong> &nbsp;·&nbsp; <a href="README.zh-CN.md">简体中文</a></p>
  <p align="center" style="text-align: center;">
    <a href="https://github.com/steampixel007/Dipper/releases/latest"><img src="https://img.shields.io/github/v/release/steampixel007/Dipper?style=flat-square&label=Release&labelColor=23201C&color=615B52" alt="Latest Release"></a>
    <a href="https://github.com/steampixel007/Dipper/actions/workflows/check.yml"><img src="https://img.shields.io/github/actions/workflow/status/steampixel007/Dipper/check.yml?branch=main&style=flat-square&label=Checks&labelColor=23201C" alt="CI Checks"></a>
    <a href="#download"><img src="https://img.shields.io/badge/Platform-Windows%20%C2%B7%20macOS%20%C2%B7%20Linux-615B52?style=flat-square&labelColor=23201C" alt="Platforms"></a>
    <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.3-615B52?style=flat-square&labelColor=23201C" alt="Go 1.27.3"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-615B52?style=flat-square&labelColor=23201C" alt="MIT License"></a>
    <a href="https://awesomemygo.dev/apps/dipper"><img src="https://awesomemygo.dev/badge.svg" height="20" alt="Listed on Awesome MyGo"></a>
  </p>
  <p align="center" style="text-align: center;">
    <a href="https://github.com/steampixel007/Dipper/releases/latest"><strong>Download Latest</strong></a> &nbsp;·&nbsp;
    <a href="#why-dipper">Why Dipper</a> &nbsp;·&nbsp;
    <a href="#how-it-works">How It Works</a> &nbsp;·&nbsp;
    <a href="#download">Install</a> &nbsp;·&nbsp;
    <a href="docs/usage.md">User Guide</a>
  </p>
  <p align="center" style="text-align: center; margin-top: 24px;">
    <img src="docs/assets/readme/hero-browse.png" width="960" alt="Dipper seasonal anime catalog and detail drawer in Xuan Paper Light theme" style="display: block; margin: 0 auto;">
  </p>
</div>

---

## Why Dipper?

Following seasonal anime shouldn't mean wrestling with separate BitTorrent clients, hand-written filters, and trying to remember which episode you stopped at last week.

- **Ready in 30 seconds** — One lightweight native app with downloading built right in. No browser wrapper, no separate BT client, no server setup.
- **No more version guesswork** — Choose your subtitle language and quality preference once. Dipper picks the main ongoing release, prefers `v2` fixes, and lets you pick by example when a fansub uses unusual titles.
- **Watch, pause, and resume to the second** — Automatically pairs with `mpv` or `IINA` to remember your exact timestamp and mark finished episodes watched, or falls back to your default player. Desktop alerts tell you the moment new episodes finish downloading.
- **Calm, poster-first design** — Warm Xuan Paper Light and Pine-Soot Dark themes keep the interface quiet so the anime artwork shines.

## How It Works

### 1. Browse and lock in a version

Explore Mikan by season, weekday, or title search, and click any poster for its synopsis, broadcast date, fansub groups, and Bangumi link. Dipper automatically recommends a matching version — download aired episodes now or only follow future ones in one click.

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/01-version-setup.png" width="920" alt="Dipper version setup recommending 1080p Simplified Chinese releases" style="display: block; margin: 0 auto;">
</div>

### 2. Quiet automatic downloads

While Dipper sits out of the way in the system tray or macOS Dock, it checks your followed shows every 15 minutes and downloads new episodes automatically into clean `anime/fansub-group/` folders.

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/02-downloads.png" width="920" alt="Dipper downloads view showing live speeds, progress bars, and seeding status" style="display: block; margin: 0 auto;">
</div>

### 3. Pick up right where you left off

Click a completion notification or any poster in **我的追番** (My Follows) to jump into its episode library. Hit **继续观看** (Continue) to resume to the exact second in `mpv` or `IINA`, track unwatched episodes at a glance, or open the folder and backfill older releases anytime.

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/03-episode-library.png" width="920" alt="Dipper episode library showing continue-watching button, resume progress bar, watched status, and active download" style="display: block; margin: 0 auto;">
</div>

## Xuan Paper Light × Pine-Soot Dark

Switch anytime between **浅色** (Light), **夜间** (Dark), and **跟随系统** (Follow System) in Settings — with smooth motion and platform-native keyboard shortcuts (`Ctrl+K` / `⌘K`, `Ctrl+F` / `⌘F`, `/`, `Alt+Left` / `⌘[`, `Esc`).

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/04-themes.png" width="960" alt="Side-by-side preview of Dipper in Xuan Paper Light and Pine-Soot Dark themes" style="display: block; margin: 0 auto;">
</div>

## Download

Open the [latest release](https://github.com/steampixel007/Dipper/releases/latest), expand **Assets**, and pick the package for your platform:

| Platform | Recommended | Portable / Archive | How to open |
| --- | --- | --- | --- |
| Windows x64 (Intel / AMD) | `dipper_*_windows_amd64_setup.exe` | `dipper_*_windows_amd64.zip` | Run the installer and launch from Start Menu, or extract the ZIP and run `Dipper.exe`. |
| macOS (Apple Silicon) | `dipper_*_darwin_arm64.dmg` | `dipper_*_darwin_arm64.tar.gz` | Open the DMG (or extract the archive), drag `Dipper.app` to Applications, and launch. |
| macOS (Intel) | `dipper_*_darwin_amd64.dmg` | `dipper_*_darwin_amd64.tar.gz` | Open the DMG (or extract the archive), drag `Dipper.app` to Applications, and launch. |
| Debian / Ubuntu x64 | `dipper_*_linux_amd64.deb` | `dipper_*_linux_amd64.tar.gz` | Run `sudo apt install ./dipper_*_linux_amd64.deb` and launch from your app menu. |

> [!NOTE]
> Dipper's interface is currently in Simplified Chinese. Install `mpv` (or `IINA` on macOS) for second-level resume and automatic watched tracking; otherwise Dipper plays through your system default player. Every release includes `SHA256SUMS` for verification — see the [User Guide](docs/usage.md) for OS trust notices, Linux tarball dependencies, data folders, and in-app updates.

<details>
<summary><strong>More controls &amp; Settings preview</strong> (concurrency, proxies, Trackers, routes, updates)</summary>

<br>

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/05-settings.png" width="960" alt="Dipper settings pages showing theme preview cards, Mikan route selector, mpv detection, desktop alerts, and in-app updates" style="display: block; margin: 0 auto;">
</div>

| Area | Highlights |
| --- | --- |
| **Smart matching** | Remembers subtitle language (`不限`/`简体`/`繁体`) and priority (`画质`/`兼容性`/`省空间`), prefers `v2` revisions, alerts when different releases share an episode, supports single-episode swaps, and includes two-step pick-by-example (`按原标题自选`). |
| **Transfer & seeding** | Adjustable download concurrency (`1–10`, default `3`), shared upload cap (default `1 MiB/s`), and customizable seeding time/ratio limits (pauses, sleep, and offline periods don't count). |
| **Network & sources** | Switch Mikan routes with live testing, use system or custom authenticated proxies, and manage Trackers with built-in XIU2 presets and online lists. |
| **Playback & library** | Auto-detects `mpv` / `IINA` with a 3-second resume rewind, `全部 / 待看` unwatched filter, batch mark-as-watched, batched desktop completion notifications, retained download history by default with optional deletion of exclusive downloads when unsubscribing, file picker, and **在文件夹中显示** (Show in folder). |
| **In-app updates** | Optional daily checks and background downloads for stable GitHub releases, verified before a clean one-click restart update. |

</details>

## Development

Dipper is written in pure Go (`CGO_ENABLED=0` for release builds) using [MyGo Native UI](https://github.com/egoist/mygo). Clone the repo and build with the Go version pinned in [go.mod](go.mod):

| Platform | Build & Test | Run |
| --- | --- | --- |
| Windows (PowerShell) | `powershell -ExecutionPolicy Bypass -File scripts/build.ps1 -Test` | `.\bin\dipper.exe` |
| macOS / Linux | `sh scripts/build.sh --test` | `./bin/dipper` |

### Documentation

| Document | Description |
| --- | --- |
| [User Guide](docs/usage.md) | Installation, in-app updates, workflow details, transfer policy, and file paths |
| [Development Guide](docs/development.md) | Local setup, diagnostic flags, rendering previews, and verification |
| [Architecture](docs/architecture.md) | High-level structure and package boundaries |
| [Subsystems](docs/subsystems/README.md) | Invariants and test coverage for `core`, `downloader`, `source`, `instance`, `update`, `player`, and `gui` |
| [Design System](DESIGN.md) | Warm monochrome tokens, typography, motion, and interaction specifications |
| [Contributing](CONTRIBUTING.md) | Pull request process and Developer Certificate of Origin (DCO) sign-off |

## About the Name

Dipper is named after the white-throated dipper (河乌), a small songbird that dives into rushing mountain streams to forage. Here, the torrents bring back your anime.

## License

Dipper's original code and documentation are released under the [MIT License](LICENSE). Keep the copyright and license notices when redistributing. The license does not grant trademark rights to the Dipper name or logo.

See [THIRD-PARTY.md](THIRD-PARTY.md) for third-party dependencies and Mikan sample data notices. Contributions require a Developer Certificate of Origin (DCO) sign-off; see [CONTRIBUTING.md](CONTRIBUTING.md).
