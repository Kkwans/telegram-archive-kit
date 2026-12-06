<div align="center">

# Telegram Archive Kit

**把 Telegram 聊天变成一个完全离线、可检索、可长期保存的本地网页档案库。**

Windows 桌面客户端 + 终端版。内置多连接分块续传下载引擎与独立网络代理，兼容 [tdl](https://github.com/iyear/tdl) 与 Telegram Desktop 官方导出，
把「在线拉取 → 分块续传下载 → 增量归档 → 离线网页生成 → 局域网/Tailscale 部署 → 日常浏览」串成一条完整的本地流水线，所有数据始终掌握在你自己的硬盘或 NAS 上。

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11%20x64-0078D6.svg)](#-环境要求)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Release](https://img.shields.io/github/v/release/Kkwans/telegram-archive-kit?color=2f6bff)](https://github.com/Kkwans/telegram-archive-kit/releases)

简体中文 · [English](README_EN.md) · [下载最新版本](https://github.com/Kkwans/telegram-archive-kit/releases/latest) · [更新日志](CHANGELOG.md)

</div>

---

## 目录

- [这是什么](#这是什么)
- [界面预览](#-界面预览)
- [核心功能](#-核心功能)
- [环境要求](#-环境要求)
- [快速开始](#-快速开始)
- [工作原理](#-工作原理)
- [档案库结构](#-档案库结构)
- [从源码构建](#-从源码构建)
- [文档导航](#-文档导航)
- [数据、隐私与安全](#-数据隐私与安全)
- [常见问题](#-常见问题)
- [参与贡献](#-参与贡献)
- [许可证与致谢](#-许可证与致谢)

---

## 这是什么

**Telegram Archive Kit（TAK）** 是一款面向 Windows 的 Telegram 聊天归档与离线浏览客户端（同时提供无依赖终端版 `TelegramArchiveKit-Console.exe`，适合排障与自动化场景）。

它解决两个常见痛点：

- Telegram Desktop 自带的导出功能虽然能生成 `result.json` 与 HTML，但**无法增量更新、不能按缺失媒体补齐、遇到几十 GB 的大聊天翻阅卡顿**；
- 纯下载工具（如 `tdl`）只管把文件拉下来，**缺乏档案库管理、断点分片保护、可视化任务看板与美观的离线浏览体验**。

TAK 将完整流程整合为一套本地桌面工作台：支持直接在线增量拉取、导入 `result.json` 或继承官方 `ChatExport`，通过内置多连接分块续传引擎高效下载缺失媒体，生成纯静态、无需服务端的 **Prism Archive 离线网页**，并可选一键部署到局域网或 Tailscale 设备，让手机、平板与电脑随时畅享归档内容。

> ⚠️ 本工具仅用于**个人聊天记录的备份与查阅**，请遵守 Telegram 服务条款及所在地法律法规，请勿用于批量抓取他人数据。

---

## 📸 界面预览

### 桌面端总览与本地聊天管理
无边框 Win11 Mica 材质、深浅主题切换、左侧自定义分组与拖拽排序、全场景原生质感右键菜单与自定义系统托盘浮窗。

![桌面端首页仪表盘](docs/images/desktop-home.png)

### 任务中心与分块续传下载看板
独立准备阶段与下载阶段双进度环、全周期多状态速度曲线（支持 5 分钟至 2 小时与「完整」全周期视角，语义区分准备中 / 已暂停 / 重连网络 / 等待重试）、实时分片进度与暂停进度保留。

![任务中心下载看板](docs/images/desktop-task-detail.png)

### 内置独立网络代理
内置隔离的 Mihomo 代理核心，自动探测物理出站网卡，不接管系统代理或外部 TUN，仅服务于 TAK 下载与在线请求；支持订阅导入、节点测速、自定义分组、故障转移 / 自动最优 / 负载均衡与实时流量监控。

![内置独立网络代理](docs/images/desktop-proxy.png)

### 系统设置与日志缓存维护
清晰的分段分类与居中单栏排版、统一左对齐控件、标题悬停提示，内置日志与缓存空间统计及定时自动清理能力。

![系统设置与维护](docs/images/desktop-settings.png)

---

## ✨ 核心功能

### 📥 内置分块续传下载引擎（兼容 tdl）
- **真正的文件级断点续传**：内置基于 `gotd/td` 的多 TCP 连接分块下载引擎，本地持久化分片位图与 `.part` 缓存；大文件在暂停、断网、切换代理节点或重启软件后，直接从精确断点无缝续传，绝不白费流量。
- **代理切换自动无缝恢复**：下载过程中切换代理节点、策略或重启代理核心时，自动动态获取最新代理端口并秒级重建连接池，无需手动重启任务。
- **双引擎可选**：默认使用内置分块续传引擎，也可在系统设置中一键切换至外部 `tdl.exe` 兼容模式（`tdl` 缺失时自动从官方 Release 安装并做 SHA-256 校验）。
- **下载前统计与空间保护**：所有写入磁盘的下载入口（在线更新、一键同步、补全缺失、同步全部缺失）均先统计待补媒体数量、类型构成与预计大小，并核对磁盘剩余空间，空间不足时直接拦截。

### 🌐 在线聊天与增量归档
- 直接复用本机登录会话读取完整对话列表、类型、未读数、置顶状态、最后消息与真实头像。
- 支持私聊 / 群组 / 频道 / 归档夹 / 「我拥有的」多维筛选、搜索与 Shift 范围批量选择，统一统计后批量归档。
- 已归档聊天按最大 Message ID 增量拉取新消息，并同时核对档案库真实缺失媒体；即使此前下载中途停止，也不会误报「已是最新」。

### ⏱️ 后台定时同步计划
- 在「任务中心 → 同步计划」中为指定聊天配置每日或每周自动同步，可选仅归档消息或同步指定媒体类型，新聊天支持「最近 30 天 / 从现在开始 / 全部历史」首次同步范围。
- 精细化任务阶段反馈：任务启动后即可进入详情页，实时查看准备阶段进度（解析聊天、拉取新消息、扫描缺失、更新索引）与下载阶段进度；失败项支持按聊天查看具体原因、跳过或重试。
- 关闭主窗口后驻留系统托盘继续执行，错过轮次在条件恢复后自动补跑；支持随 Windows 开机自启。

### 🛡️ 内置独立网络代理
- 与外部代理软件和系统 TUN 完全隔离，自动绑定物理网卡直出，仅接管 TAK 内部流量。
- 支持 Clash/Mihomo 订阅 URL 或本地配置导入、并发测速、地区与倍率标签筛选、自定义策略分组、故障转移 / 自动最优 / 负载均衡策略，以及实时流量监控与历史流量统计。

### 🖥️ 桌面工作台与媒体浏览
- **本地聊天整理**：自定义分组、自定义显示名称与头像，支持侧边栏聊天组内拖拽排序、跨分组拖拽移动与分组调序（客户端与离线网页共用整理结果）。
- **全场景原生右键菜单与托盘浮窗**：彻底屏蔽 WebView2 默认网页右键，针对侧边栏聊天/分组、档案管理、在线聊天、任务中心、同步计划、代理节点与媒体画廊提供专属菜单；系统托盘采用软件同款亚克力圆角浮窗，支持实时代理状态与快捷跳转。
- **内置媒体查看器**：图片单击放大 / 双击还原、滚轮锚点缩放与拖拽平移；视频支持窗口级沉浸全屏、长按倍速、最高 300% 音量增益、画中画与自动连播，快捷键参数全部可调。
- **日志与缓存维护**：内置空间占用统计与按时间范围手动清理（日志、临时浏览缓存、陈旧分片），并支持后台每小时定时自动清理过期日志（默认保留 72 小时）。

### 📂 多档案库、官方导出继承与远程挂载
- **继承官方 ChatExport**：支持纳管（同盘秒迁）、引用原目录（零复制）与复制三种模式，按 Message ID 复用已有媒体，缺什么补什么。
- **跨库迁移与合并**：支持多档案库切换、新建、库间合并与聊天抽取；跨盘拷贝采用 `.tak-part` 临时文件 + 低 I/O 优先级，崩溃安全。
- **远程档案库与开机自启挂载**：原生支持 SMB / UNC、应用内 SSH / SFTP 与 `rclone` 挂载（含独立「开机自动挂载指定 SSH 盘符」与自动重连校验）。

### 🌍 Prism Archive 离线网页与一键网页部署
- **纯静态离线浏览**：内置 [telegram-export-beautifier](https://github.com/Kkwans/telegram-export-beautifier) 完整主题，提供智能合并等六种消息呈现模式、全文搜索、跨页日期导航与相册灯箱，纯 `file://` 打开即可用。
- **局域网 / Tailscale 网页部署**：在桌面端「网页部署」一键发布单个聊天或整个档案库，支持绑定局域网网卡与 Tailscale，提供访问地址复制与手机扫码打开，可选退出客户端后后台常驻、开机自启与故障自动重启。

---

## 🖥 环境要求

| 项目 | 要求 |
|---|---|
| 操作系统 | Windows 10 / 11（x64） |
| 运行时依赖 | 无（tdl、FFmpeg、Mihomo 核心均支持按需自动安装或手动导入） |
| 运行库 | 桌面端依赖系统 WebView2（Windows 11 自带；Windows 10 如缺失请安装 Microsoft Edge WebView2 Runtime） |
| 网络 | 登录、在线拉取与媒体下载需要访问 Telegram（可直接使用内置独立网络代理）；离线网页浏览无需联网 |
| 磁盘 | 视聊天媒体规模而定，建议使用 NTFS 文件系统并预留充足空间 |

---

## 🚀 快速开始

1. **下载运行**：从 [Releases](https://github.com/Kkwans/telegram-archive-kit/releases) 下载最新 ZIP 包并解压，双击 `TelegramArchiveKit.exe` 启动桌面客户端（终端版为 `TelegramArchiveKit-Console.exe`，两者共用同一档案库）。
2. **选择档案库目录**：首次启动选择数据存放位置（默认 `文档\Telegram Archive Library`），也可通过「档案管理 → 网络位置」挂载 NAS / SMB / SSH 远程库。**后续升级版本请保留该目录。**
3. **配置网络与登录**：如需代理可在「网络代理」导入订阅并开启独立代理；随后在「账号管理」扫码或使用手机号验证码登录 Telegram。
4. **开始归档**：
   - 在「在线聊天」直接勾选需要归档的私聊、群组或频道，一键批量归档；
   - 或直接把 Telegram Desktop 导出的 `result.json` / `ChatExport` 目录拖进窗口导入并补全缺失媒体；
   - 如需定期自动备份，前往「任务中心 → 同步计划」创建定时任务。
5. **随时浏览**：在桌面端直接浏览媒体网格与音视频，或点击「打开归档库网页」查看离线 `index.html`，也可通过「网页部署」分享给局域网 / Tailscale 设备。

> 💡 **平滑升级**：解压新版本到新目录并指向原档案库即可直接复用全部历史媒体与消息数据，无需重新下载。

---

## 🔭 工作原理

```text
┌─────────────────────── Telegram Archive Kit（桌面客户端 / 终端版）────────────────────────┐
│                                                                                           │
│  数据来源                         下载与代理引擎                       档案库 Archive Library│
│  ┌──────────────────┐            ┌──────────────────────────┐        ┌──────────────────┐ │
│  │ 在线增量拉取      ├───┐        │ 内置多连接分块续传引擎    │        │ chats/chat_名_ID │ │
│  │ result.json 导入  ├───┼───────▶│ 断点位图 / 节点热切自愈  ├───────▶│  ├ source/       │ │
│  │ ChatExport 继承   ├───┘        │ 独立内置 Mihomo 网络代理 │        │  ├ media/ files/ │ │
│  └──────────────────┘            │ （可选 tdl.exe 兼容模式） │        │  └ thumbs/ data/ │ │
│                                  └──────────────────────────┘        └────────┬─────────┘ │
│                                                                               │           │
│  Prism Archive 构建流水线（扫描 → 缩略图/封面 → 搜索与日期索引 → 静态 HTML）      ▼           │
│  ┌───────────────────────────────────────────────────────────────────────────────────────┐│
│  │       index.html + messages*.html（纯静态离线浏览 · 一键局域网 / Tailscale 部署）        ││
│  └───────────────────────────────────────────────────────────────────────────────────────┘│
└───────────────────────────────────────────────────────────────────────────────────────────┘
```

- **核心技术栈**：后端由 Go 编写（终端版零第三方依赖；桌面端基于 Wails v3 + React 19 + TypeScript），两者共用同一套归档存储引擎。
- **内置美化主题**：完整集成 [telegram-export-beautifier](https://github.com/Kkwans/telegram-export-beautifier) 主题资源，随程序离线分发，不依赖任何外部 CDN。
- **配置文件位置**：`%APPDATA%\TelegramArchiveKit\config.json`；断点续传与本机运行缓存位于 `%LOCALAPPDATA%\TelegramArchiveKit\`。

---

## 📁 档案库结构

```text
Telegram Archive Library/            ← 档案库根目录（升级软件时请保留）
├── index.html                       ← 档案库首页入口
├── library.json / library-data.js   ← 聊天清单、分组与统计数据
├── chat-groups.json                 ← 自定义分组、排序与展示设置
├── assets/                          ← 离线网页样式、脚本与主题资源
├── .logs/                           ← 运行与下载日志（支持自动定时清理）
├── .runtime/                        ← 下载计划等运行时临时文件
└── chats/
    └── chat_聊天名称_日期_ChatID/     ← 每个聊天一个独立工作区
        ├── workspace.json           ← 聊天元数据
        ├── source/
        │   ├── result.json          ← 合并后的消息源数据
        │   └── history/             ← 每次导入的原始快照
        ├── media/                   ← 图片 / 视频 / 音频
        ├── files/                   ← 文档、压缩包等非媒体文件
        ├── thumbs/                  ← 720px 缩略图与视频封面缓存
        ├── data/                    ← 分片消息数据、搜索索引与日期索引
        ├── messages.html …          ← 离线网页分页
        └── archive-report.json      ← 构建统计与缺失报告
```

更多数据安全与目录边界说明请参阅 [数据与目录结构](docs/DATA_FORMAT.md)。

---

## 🛠 从源码构建

```bash
# 环境要求：Go 1.26+（桌面端模块）、Node.js 20+ / npm（前端）、Python 3（构建脚本）
git clone https://github.com/Kkwans/telegram-archive-kit.git
cd telegram-archive-kit

# 一键测试、前端编译、构建双端 Win64 可执行文件并做 PE 子系统校验
python scripts/build_windows.py --target all

# 产出：
#   TelegramArchiveKit.exe          桌面客户端（Windows GUI，子系统 2）
#   TelegramArchiveKit-Console.exe  终端版（控制台，子系统 3）

# 如需生成带 SHA-256 校验的发布压缩包：
python scripts/build_windows.py --target all --zip
```

---

## 📚 文档导航

| 文档 | 内容 |
|---|---|
| [文档索引](docs/README.md) | 全部文档目录导航 |
| [使用指南](docs/USAGE.md) | 安装、登录、导入、ChatExport 继承、多磁盘管理与下载参数说明 |
| [在线能力与增量归档](docs/ONLINE_TDL_3.0.md) | 在线会话复用、增量拉取与合并策略 |
| [远程档案库](docs/REMOTE_LIBRARY_3.0.md) | SMB / UNC、SSH / SFTP、rclone 挂载与离线缓存说明 |
| [数据与目录结构](docs/DATA_FORMAT.md) | 档案库布局、数据安全边界与配置文件位置 |
| [存储与 SQLite](docs/STORAGE_SQLITE.md) | 媒体目录与索引存储设计 |
| [故障排查](docs/TROUBLESHOOTING.md) | 下载异常、登录失败、缩略图与网页浏览常见问题 |
| [更新日志](CHANGELOG.md) | 各版本完整变更记录 |
| [第三方组件与来源](docs/THIRD_PARTY.md) | 第三方依赖来源与开源许可证说明 |

---

## 🔐 数据、隐私与安全

- 所有聊天记录、媒体文件与索引均保存在你指定的本地或远程档案库目录，TAK 不会向任何第三方服务器上传聊天内容。
- Telegram 登录会话仅保存在本机 `%USERPROFILE%\.tdl`，TAK 不额外记录明文密码。
- 已完成下载的媒体永不误删；0 字节异常残留自动清理；删除归档与分组等操作均需二次确认。
- 桌面端与终端版之间具备命名互斥锁保护，防止并发写入同一档案库造成数据损坏。
- 日志文件仅用于排错诊断，不参与前端数据展示，可在「系统设置 → 日志与缓存」随时手动清理或开启定时自动清理。

---

## ❓ 常见问题

<details>
<summary><b>暂停大文件下载或中途切换代理节点会丢失已下载进度吗？</b></summary>

不会。使用默认的「内置分块续传引擎」时，下载器会在本地持续记录分片位图与 `.part` 缓存，暂停或重启后直接从精确断点继续；下载过程中切换代理节点或策略后，连接池会自动重建并恢复传输。
</details>

<details>
<summary><b>在线更新提示消息已最新，但本地仍有缺失媒体怎么办？</b></summary>

增量预览会同时核对 `result.json` 与磁盘实际媒体文件。即便消息记录已是最新，若此前下载中途停止导致本地缺失文件，预览弹窗也会准确提示缺失数量，直接点击补全即可。
</details>

<details>
<summary><b>日志文件越积越多，清理会影响历史任务或统计吗？</b></summary>

不会。任务记录、速度曲线、聊天统计与同步计划全部独立存储，日志文件仅用于排错查看。你可以在「系统设置 → 日志与缓存」开启定时自动清理（默认保留 72 小时）或按自定义时间范围一键清理。
</details>

<details>
<summary><b>升级新版本需要重新下载历史媒体吗？</b></summary>

不需要。将新版本解压到新目录并指向原档案库即可直接复用全部媒体与消息数据；如需更新离线网页模板，执行「重建网页」即可。
</details>

<details>
<summary><b>网页里的视频没有封面图？</b></summary>

视频封面需要 FFmpeg 解码。程序会在需要时自动下载安装 FFmpeg（含 SHA-256 校验）；如网络受限，可手动安装并确保 `ffmpeg -version` 可用后重新生成网页。
</details>

<details>
<summary><b>支持 Linux / macOS 吗？</b></summary>

目前桌面客户端与控制台 TUI 面向 Windows 10/11 x64 设计。部分 CLI 子命令（`version`、`selftest`、`verify`）可在其他平台运行，完整桌面功能暂仅支持 Windows。
</details>

更多问题请参阅 [故障排查](docs/TROUBLESHOOTING.md)，或提交 [Issue](https://github.com/Kkwans/telegram-archive-kit/issues)。

---

## 🤝 参与贡献

欢迎提交 Issue 与 Pull Request：

- 反馈问题时请附上相关日志（**提交前请务必抹去个人聊天名称与隐私信息**）；
- 提交代码前请运行 `python scripts/build_windows.py --target all` 确保测试、类型检查与构建全部通过；
- 新功能建议先通过 Issue 讨论方案。

---

## 📄 许可证与致谢

本项目基于 [MIT License](LICENSE) 开源。

- [gotd/td](https://github.com/gotd/td) — 纯 Go Telegram MTProto 客户端库，驱动在线会话与内置分块续传引擎
- [iyear/tdl](https://github.com/iyear/tdl)（AGPL-3.0）— 强大的 Telegram 下载工具（运行时按需独立调用，不捆绑源码）
- [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) — 内置独立网络代理核心（运行时按需安装/调用）
- [Wails v3](https://wails.io) — 轻量高效的 Go + WebView2 桌面应用框架
- [telegram-export-beautifier](https://github.com/Kkwans/telegram-export-beautifier) — Prism Archive 离线网页美化主题

详见 [第三方组件与来源](docs/THIRD_PARTY.md)。

---

<div align="center">

如果这个项目对你有帮助，欢迎点一个 ⭐ Star

</div>
