<div align="center">

# Telegram Archive Kit

**把 Telegram 聊天、照片、视频和文件收进自己的档案库，断网后也能搜索和翻阅。**

[下载 Windows x64 正式版](https://github.com/Kkwans/telegram-archive-kit/releases/latest) · [快速开始](#快速开始) · [使用指南](docs/USAGE.md) · [更新日志](CHANGELOG.md) · [English](README_EN.md)

</div>

Telegram Archive Kit（TAK）可以直接归档在线聊天，也能接着整理 Telegram Desktop 已导出的记录。第一次保存历史消息，之后按需更新新消息、补齐缺失的媒体。打开档案库里的 `index.html`，就能用浏览器离线阅读。

![桌面首页，可查看聊天、消息、媒体构成、磁盘空间与最近任务](docs/images/desktop-home.jpg)

> 截图使用示例数据。请只归档有权保存的内容，并妥善保管聊天记录、媒体和登录会话。

## 快速开始

1. 在 [最新正式版](https://github.com/Kkwans/telegram-archive-kit/releases/latest) 的 **Assets** 中下载以 `_windows-x64.zip` 结尾的压缩包。完整解压后运行 `TelegramArchiveKit.exe`。压缩包另含终端版 `TelegramArchiveKit-Console.exe`。
2. 选择**档案库目录**。建议与程序目录分开，预留足够的媒体存储空间。已有档案库时，选包含 `library.json` 的根目录。
3. 按下面的表格选择入口。首次使用建议先归档一个小聊天，核对消息、媒体和网页后再批量操作。

| 你手头有什么 | 从哪里开始 | 下一步 |
| --- | --- | --- |
| 可以登录的 Telegram 账号 | **账号管理** → 扫码或验证码登录 | 打开**在线聊天**，选中私聊、群组或频道，核对预览后开始归档 |
| Telegram Desktop 导出的 `result.json` | 首页 → **导入 result.json** | 选择机器可读的 JSON 文件，导入后按需补齐媒体 |
| 带有 `messages.html` 和媒体目录的官方导出 | **档案管理** → **导入官方 ChatExport** | 选择一个导出目录，或包含多份导出的父目录，确认媒体存放方式 |
| 以前用 TAK 保存的档案库 | **档案管理** → 切换到原档案库 | 直接查看本地聊天，或从首页**更新全部聊天** |

在**任务中心**查看处理结果。完成后点击**聊天详情**查看对应档案，或点**打开档案库网页**进入浏览器。

**运行环境**　桌面端面向 Windows 10 / 11 x64，需要 Microsoft Edge WebView2 Runtime。登录、更新消息和下载缺失文件时需要联网。查看已生成的本地网页无需登录或启动桌面端。

<details>
<summary>如何校验下载的压缩包？</summary>

从同一发布页下载配套的 `.sha256` 文件。在下载目录打开 PowerShell，选择需要校验的压缩包，比较输出与校验文件首列的 SHA-256 值。

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath (Read-Host "输入 ZIP 文件路径")
```

</details>

## 更新聊天与补齐媒体

**想保存新消息**时，进入**在线聊天**，筛选「本地已有」并选择目标聊天。TAK 按聊天 ID 识别档案，在同一个聊天内按消息 ID 合并记录。遇到同名群组，请核对列表中的 ID。更新前可以查看消息、媒体类型和预计下载量。

**消息已是最新，图片或视频仍有缺失**时，可以从本地聊天补齐媒体。程序会根据本地消息记录和磁盘文件核对缺口。可复用的文件会保留，能否重新下载缺失内容取决于当前账号是否仍可访问原消息。

**希望定期更新**时，进入**任务中心 → 同步计划 → 新建计划**，选择聊天、每天或每周的运行时间，以及仅同步消息或同时下载哪些媒体。新聊天可选择最近 30 天、从现在开始或全部历史。到点时请保持程序运行、账号可用、档案库在线。

## 看懂下载任务

![同步任务详情，展示实时速度、下载量、媒体分类、并发参数和文件进度](docs/images/desktop-task-detail.jpg)

- **准备中**会显示当前步骤和处理数量。总量已知时，进度按工作量估算，和后续的文件下载进度分开计算。
- **正在下载**可查看每个文件的已下载量、总大小、进度、实时速度和预计剩余时间。内置下载器支持分块续传，也可选用 tdl 兼容模式。
- **最近完成**保留文件大小、消息 ID、平均速度和耗时。不到一秒的传输用毫秒显示。点击**全部记录**查看更多文件。
- **速度曲线**可切换时间范围。查看「完整」时，长任务的历史数据会按区间汇总，保留均速和峰值。
- **任务信息**列出开始时间、累计耗时及预计剩余时间，结束后显示结束时间和执行结果。批量任务可从对应聊天行进入详情。

![深色模式下的正在下载和最近完成列表，可对照文件大小、速度与耗时](docs/images/desktop-transfers.jpg)

### 中断后怎么继续

| 遇到的情况 | 建议操作 |
| --- | --- |
| 暂停或网络中断 | 保留原档案库和分片缓存，恢复连接后在任务详情继续下载 |
| 部分文件失败、跳过或任务终止 | 等待网页收尾完成，先查看已落盘的文件，再按需补齐剩余媒体 |
| 文件已下载，网页仍看不到或缺少视频封面 | 查看任务中的网页生成提示，确认 FFmpeg 可用后点**重建网页**。多个聊天可用**档案管理 → 重建全部网页** |
| 历史任务无法打开对应聊天 | 确认当前档案库与任务所属档案库一致，检查聊天或子任务记录是否仍在 |

## 离线浏览与跨设备访问

![Prism Archive 离线档案网页示例](docs/images/web-archive.jpg)

在「打开档案库网页」右侧的下拉菜单中选择样式，或双击档案库根目录中的对应文件。三套网页共用一份消息和媒体。

| 网页 | 本地入口 | 适合的用法 |
| --- | --- | --- |
| 经典版 · Prism Archive | `index.html` | 保留熟悉的界面和操作，按日期、关键词查找消息 |
| 映序 | `reader.html` | 在完整时间线中看大图、视频和相册，用缩略图定位上下文，跨聊天整理收藏或找回最近看过的内容 |
| 拾光 | `gallery.html` | 直接浏览媒体墙，搜索说明、文件名或消息 ID，随时跳回原消息 |

映序和拾光使用同一套灯箱。点击图片或视频，可从下方胶片带切换内容，也可以查看图注、收藏、放映或下载。用同一浏览器访问同一个地址时，两套网页共享收藏。

- **手机和平板**　在「网页部署」勾选一套或多套主题，指定默认入口，选择局域网网卡或 Tailscale 并启动部署。切换主题地址即可复制链接或扫码。各主题共享端口和聊天范围，**选择拾光仍可访问原消息**。请只向可信设备开放，并保持主机和服务运行。
- **NAS 与网络盘**　可使用 SMB / UNC 网络位置或配置远程连接。网络盘离线时先恢复连接，再更新或重建档案。详见[远程档案库说明](docs/README.md#在线归档与存储)。

## 网络代理

能直接连接 Telegram 时可以跳过这一项。需要独立代理时，在**网络代理**中添加配置，选择节点并测试连接。也可以配置故障转移、自动最优或负载均衡。

![网络代理的当前出口、策略、分组与节点延迟](docs/images/desktop-proxy.jpg)

侧栏底部可直接操作当前连接。点击**节点名称或卡片空白处**打开节点列表，点击**上下行速度**进入流量监控，点击**延迟**在原页面重新测速。悬停时会显示各自的操作提示。

## 备份、迁移与升级

**先确认原始媒体放在哪里。** 导入官方 ChatExport 时，「纳管」会移动文件到档案库，「复制」会保留原件并额外占用空间，「引用原目录」继续依赖原路径。使用引用模式时，请同时备份外部目录，避免随意改名或移动。

- **备份**　等写入任务结束并退出程序，备份整个档案库。`index.html` 是入口，消息、媒体和索引还依赖 `chats/`、`assets/` 等目录。详见[数据与目录结构](docs/DATA_FORMAT.md)。
- **升级**　将新包解压到单独目录，打开原档案库。使用便携模式时先检查程序目录下是否存放档案。需要应用新版网页样式时执行「重建全部网页」。
- **迁移**　复制后先抽查几个聊天的消息、图片和视频，再处理旧副本。不要让多个实例同时写入同一档案库。

## 文档与反馈

[完整文档](docs/README.md) · [使用指南](docs/USAGE.md) · [故障排查](docs/TROUBLESHOOTING.md) · [存储与索引](docs/STORAGE_SQLITE.md) · [提交问题](https://github.com/Kkwans/telegram-archive-kit/issues)

反馈时请提供使用入口、操作步骤、预期结果、实际现象及必要的脱敏日志。请勿上传完整档案库、登录会话、验证码、订阅地址或含私人消息的截图。

### 从源码构建

在 Windows 上准备 Git、Python、Go、Node.js 和 npm。Go 的工具链要求见[核心模块](https://github.com/Kkwans/telegram-archive-kit/blob/main/app/src/go.mod)和[桌面模块](https://github.com/Kkwans/telegram-archive-kit/blob/main/app/src/desktop/go.mod)，前端依赖以[锁文件](https://github.com/Kkwans/telegram-archive-kit/blob/main/app/src/desktop/frontend/package-lock.json)为准。

```powershell
git clone https://github.com/Kkwans/telegram-archive-kit.git
cd telegram-archive-kit
python scripts/build_windows.py --target all --zip
```

脚本运行核心测试、Go 静态检查、前端构建和 Windows 可执行文件检查。桌面版与终端版输出到仓库根目录，压缩包和 SHA-256 文件输出到 `dist/`。另可在 `app/src/desktop` 运行 `go test ./...`，在其 `frontend` 目录运行 `npm test`。

本项目使用 [MIT 许可证](LICENSE)。感谢 [gotd](https://github.com/gotd/td)、[tdl](https://github.com/iyear/tdl)、[Mihomo](https://github.com/MetaCubeX/mihomo)、[Wails](https://wails.io) 和 [telegram-export-beautifier](https://github.com/Kkwans/telegram-export-beautifier)。依赖和资源的授权说明见[第三方组件](docs/THIRD_PARTY.md)。
