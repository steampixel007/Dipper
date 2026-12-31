<div align="center" style="text-align: center;">
  <img src="cmd/dipper/assets/dipper-icon.png" width="84" height="84" alt="Dipper 应用图标" style="display: block; margin: 0 auto;">
  <h1 align="center" style="text-align: center; border: none; margin: 12px 0 8px;">Dipper</h1>
  <p align="center" style="text-align: center;"><strong>选好番剧与版本，剩下的交给 Dipper。</strong></p>
  <p align="center" style="text-align: center;">安静、克制的原生桌面追番工具——逛蜜柑新番、自动下新集、打开即续播，装好就能用。</p>
  <p align="center" style="text-align: center;"><a href="README.md">English</a> &nbsp;·&nbsp; <strong>简体中文</strong></p>
  <p align="center" style="text-align: center;">
    <a href="https://github.com/steampixel007/Dipper/releases/latest"><img src="https://img.shields.io/github/v/release/steampixel007/Dipper?style=flat-square&label=Release&labelColor=23201C&color=615B52" alt="最新版本"></a>
    <a href="https://github.com/steampixel007/Dipper/actions/workflows/check.yml"><img src="https://img.shields.io/github/actions/workflow/status/steampixel007/Dipper/check.yml?branch=main&style=flat-square&label=Checks&labelColor=23201C" alt="构建检查"></a>
    <a href="#下载安装"><img src="https://img.shields.io/badge/Platform-Windows%20%C2%B7%20macOS%20%C2%B7%20Linux-615B52?style=flat-square&labelColor=23201C" alt="支持平台"></a>
    <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27.3-615B52?style=flat-square&labelColor=23201C" alt="Go 1.27.3"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-615B52?style=flat-square&labelColor=23201C" alt="MIT 许可"></a>
    <a href="https://awesomemygo.dev/apps/dipper"><img src="https://awesomemygo.dev/badge.svg" height="20" alt="已被 Awesome MyGo 收录"></a>
  </p>
  <p align="center" style="text-align: center;">
    <a href="https://github.com/steampixel007/Dipper/releases/latest"><strong>下载最新版</strong></a> &nbsp;·&nbsp;
    <a href="#为什么用-dipper">核心体验</a> &nbsp;·&nbsp;
    <a href="#三步开启省心追番">使用流程</a> &nbsp;·&nbsp;
    <a href="#下载安装">下载安装</a> &nbsp;·&nbsp;
    <a href="docs/usage.md">使用指南（英文）</a>
  </p>
  <p align="center" style="text-align: center; margin-top: 24px;">
    <img src="docs/assets/readme/hero-browse.png" width="960" alt="Dipper 宣纸浅色番剧浏览页与右侧番剧详情侧栏" style="display: block; margin: 0 auto;">
  </p>
</div>

---

## 为什么用 Dipper？

追新番本来就该很轻松——不用再另装下载器、不用自己折腾筛选规则，也不用费劲回想上周看到了第几集。

- **装好就能追** — 轻量原生桌面应用，自带下载能力。不套浏览器壳、不用外挂 BT 客户端，打开就能开始选番。
- **版本一次挑好** — 选定字幕语言与画质偏好，自动推荐持续更新的主力版本、优先 `v2` 修订版；遇到特殊命名还能照着一条样本轻松自选。
- **看到哪就续到哪** — 自动联动本机 `mpv` / `IINA`，记住你看到第几分第几秒，下次打开接着放、看完自动标已看（未安装也会无缝用系统播放器打开），新集下完还有桌面提醒。
- **把色彩留给海报** — 宣纸浅色与松烟夜间两套克制的暖调界面，流畅动效加顺手快捷键，让你的追番库像画册一样舒服。

## 三步开启省心追番

### 1. 挑好番剧和观看版本

按季度、星期或番名逛蜜柑目录，点开海报即可看简介、开播日期、字幕组与 Bangumi 链接。进入选版本页面会自动给出推荐，一键决定全下已播集数还是只追后续更新。

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/01-version-setup.png" width="920" alt="Dipper 观看版本选择页，自动推荐 1080p 简体中文版本" style="display: block; margin: 0 auto;">
</div>

### 2. 后台安静自动下载

收起到托盘或 macOS 程序坞后，Dipper 每 15 分钟自动检查新集并排队下载，文件按 `番剧/字幕组/` 自动整理好，速度、剩余时间和分享状态随时可见。

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/02-downloads.png" width="920" alt="Dipper 下载页，展示实时速度、分组进度条与分享状态" style="display: block; margin: 0 auto;">
</div>

### 3. 点开通知或海报，接着上次继续看

点一下桌面提醒或「我的追番」里的海报就能进入剧集库。点击顶部 **继续观看** 直接衔接上次停下的秒数，哪集未看、看到哪、哪集正在下，一眼就能看清。

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/03-episode-library.png" width="920" alt="Dipper 剧集库页面，展示继续观看主按钮、续播进度条、已看未看状态与进行中下载" style="display: block; margin: 0 auto;">
</div>

## 宣纸浅色 × 松烟夜间

在「设置」中随时切换 **浅色**、**夜间** 或 **跟随系统**，支持减少动态效果与 `Ctrl+K` / `⌘K`、`Ctrl+F` / `⌘F`、`/`、`Alt+Left` / `⌘[`、`Esc` 等原生快捷键。

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/04-themes.png" width="960" alt="Dipper 宣纸浅色与松烟夜间双主题对比展示" style="display: block; margin: 0 auto;">
</div>

## 下载安装

前往 [Releases 最新版本](https://github.com/steampixel007/Dipper/releases/latest)，展开 **Assets**，选择对应平台的安装包：

| 平台 | 推荐安装包 | 免安装 / 压缩包 | 启动方式 |
| --- | --- | --- | --- |
| Windows x64（Intel / AMD） | `dipper_*_windows_amd64_setup.exe` | `dipper_*_windows_amd64.zip` | 运行安装程序后从开始菜单打开，或解压 ZIP 直接运行 `Dipper.exe`。 |
| macOS（Apple 芯片） | `dipper_*_darwin_arm64.dmg` | `dipper_*_darwin_arm64.tar.gz` | 打开 DMG（或解压压缩包），将 `Dipper.app` 拖入「应用程序」后打开。 |
| macOS（Intel 芯片） | `dipper_*_darwin_amd64.dmg` | `dipper_*_darwin_amd64.tar.gz` | 打开 DMG（或解压压缩包），将 `Dipper.app` 拖入「应用程序」后打开。 |
| Debian / Ubuntu x64 | `dipper_*_linux_amd64.deb` | `dipper_*_linux_amd64.tar.gz` | 运行 `sudo apt install ./dipper_*_linux_amd64.deb`，再从应用菜单启动。 |

> [!NOTE]
> 如需精确到秒的断点续播与看完自动标已看，推荐安装 `mpv`（macOS 亦支持 `IINA`）；未安装时将自动使用系统默认播放器。每个发行版均附带 `SHA256SUMS` 校验文件，关于首次启动安全提示、Linux 压缩包依赖、数据目录位置与应用内更新详见[使用指南（英文）](docs/usage.md)。

<details>
<summary><strong>展开查看更多设置与进阶能力</strong>（限速、代理、Tracker、多线路与自动更新）</summary>

<br>

<div align="center" style="text-align: center;">
  <img src="docs/assets/readme/05-settings.png" width="960" alt="Dipper 设置页展示主题预览卡片、蜜柑线路切换、mpv 自动检测、桌面提醒与应用内更新" style="display: block; margin: 0 auto;">
</div>

| 能力 | 具体支持 |
| --- | --- |
| **智能选版与兜底** | 记住字幕语言（不限 / 简体 / 繁体）与观看偏好（画质 / 兼容性 / 省空间），优先 `v2` 修订版，同集出现不同版本时主动提醒，支持单集换版本与两步「按原标题自选」。 |
| **下载与分享控制** | 可调同时下载数（`1–10`，默认 `3`）、全局上传限速（默认 `1 MiB/s`）、自定义做种时长与分享率上限（休眠、暂停与断网不计入做种时长）。 |
| **线路、代理与 Tracker** | 支持蜜柑计划多线路测速切换、跟随系统或带认证自定义代理，以及内置 Tracker 管理（支持 XIU2 推荐清单与在线清单订阅）。 |
| **追剧与文件管理** | `mpv` / `IINA` 自动衔接续播（回退 3 秒方便回忆剧情）、待看筛选与批量标为已看、新集完成合并桌面提醒、取消追番时默认保留下载记录，也可勾选删除该追番独占的本地文件，以及单集「查看文件」与「在文件夹中显示」。 |
| **应用内自动更新** | 支持每日自动检查或手动检查官方稳定版，可选后台自动下载，校验通过后点击重启即可平滑更新。 |

</details>

## 从源码构建

Dipper 使用纯 Go（发布构建采用 `CGO_ENABLED=0`）与 [MyGo Native UI](https://github.com/egoist/mygo)。克隆仓库后，使用 [go.mod](go.mod) 中指定的 Go 版本在仓库根目录运行：

| 平台 | 构建并测试 | 启动 |
| --- | --- | --- |
| Windows（PowerShell） | `powershell -ExecutionPolicy Bypass -File scripts/build.ps1 -Test` | `.\bin\dipper.exe` |
| macOS / Linux | `sh scripts/build.sh --test` | `./bin/dipper` |

### 相关文档

| 文档 | 内容 |
| --- | --- |
| [使用指南](docs/usage.md) | 安装方式、应用内更新、追番与传输策略、本地文件路径（英文） |
| [开发指南](docs/development.md) | 本地开发、诊断参数、界面预览渲染与验证流程（英文） |
| [项目架构](docs/architecture.md) | 整体结构与包边界说明（英文） |
| [子系统文档](docs/subsystems/README.md) | `core`、`downloader`、`source`、`instance`、`update`、`player`、`gui` 的不变量与测试覆盖（英文） |
| [设计系统](DESIGN.md) | 暖调单色令牌、排版、动效与交互规范（英文） |
| [贡献指南](CONTRIBUTING.md) | 提交规范与 Developer Certificate of Origin（DCO）签署说明（英文） |

## 名字的来历

Dipper 的名字来自河乌（white-throated dipper）——一种会潜入湍急山溪觅食的小型鸣禽。在这里，torrent 激流带回的是你想看的番。

## 开源许可

Dipper 的原创代码和文档采用 [MIT 许可证](LICENSE)。再分发时需保留版权和许可证声明。许可证不授予 Dipper 名称或标志的商标权。

第三方组件及蜜柑示例数据声明见 [THIRD-PARTY.md](THIRD-PARTY.md)。提交贡献需签署 Developer Certificate of Origin（DCO），详见[贡献指南（英文）](CONTRIBUTING.md)。
