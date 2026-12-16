# 数据与目录结构

本文档说明 Telegram Archive Kit（TAK）档案库的目录布局、各文件的作用，以及程序在数据安全上的行为边界。

## 档案库总览

```text
Telegram Archive Library/            ← 数据目录，可整体备份/迁移
├── index.html                       ← 经典版（Prism Archive）
├── reader.html                      ← 映序（时间线、媒体库、收藏和最近看过）
├── gallery.html                     ← 拾光（媒体浏览）
├── library.json                     ← 聊天清单（机器可读）
├── library-data.js                  ← 三套网页共用的聊天清单
├── chat-groups.json                 ← 旧版聊天整理数据（保留兼容读取）
├── chat-organization-history/       ← 分组、归属和显示名称的历史快照
├── assets/                          ← 网页样式、脚本
│   ├── app.css / app.js             ← 首页样式与逻辑
│   ├── tak-bridge.css/.js           ← 聊天页搜索/日期/定位桥接层
│   ├── tak-lightbox.css/.js         ← 经典版灯箱
│   ├── cinema.css/.js               ← 映序和拾光的媒体查看器
│   ├── media-light.js/.css          ← 灯箱背景取色与经典版背景样式
│   ├── reader-calendar.js           ← 映序按日期定位的月历
│   ├── media-favorites.js           ← 读取和保存当前浏览器的收藏
│   ├── media-source.js              ← 加载媒体索引和旧版说明
│   ├── tak-prelude.js               ← 六种消息合并模式
│   ├── themes.js / theme-icons.js   ← 本地网页入口清单与离线图标
│   ├── reader* / gallery*           ← 映序和拾光的界面资源
│   └── beautifier/                  ← 内置完整版美化主题（telegram-export-beautifier，style.css / script.js 与来源记录）
├── .logs/                           ← 运行日志
│   ├── tak-YYYYMMDD.log             ← TAK 日志
│   ├── tdl-*.log                    ← tdl 原始日志
│   └── last-recovery-diagnostic.txt ← 最近一次故障恢复的诊断信息
├── .runtime/                        ← 临时文件（missing.json 下载计划等），可安全删除
└── chats/                           ← 所有聊天的工作区
    └── chat_<聊天名称>__<ChatID>/    ← 每个聊天一个目录（Chat ID 用于稳定识别）
```

## 聊天工作区

```text
chat_<聊天名称>__<ChatID>/
├── workspace.json                   ← 聊天元数据（Chat ID、导入记录等）
├── .tak-presentation.json           ← 旧版可选显示设置，保留兼容读取
├── source/
│   ├── result.json                  ← 合并后的消息源数据（工作副本）
│   └── history/                     ← 每次导入的原始 JSON 快照 + 合并前快照
├── media/                           ← 图片 / 视频 / 音频（tdl 默认命名 对话ID_消息ID_文件名）
├── files/                           ← 非媒体文档（zip、rar、pdf、tgs 贴纸等）
├── thumbs/                          ← 约 720px 的缩略图缓存（按内容哈希命名）
├── data/
│   ├── archive-data.js              ← 消息数据（网页加载）
│   ├── reader-cover.js              ← 聊天封面相对路径，无可用图片时为 null
│   ├── media-index.js               ← 媒体、说明、真实相册标识和原消息页码
│   ├── search-index.js              ← 全文搜索索引
│   └── date-index.js                ← 跨页日期索引
├── messages.html, messages2.html …  ← 默认视图分页（每页 1000 条）
├── strict-messages*.html            ← 原版（严格）模式的分页
├── archive-report.json              ← 构建统计与缺失媒体报告
├── official-media-index.json        ← 官方 ChatExport 继承索引
└── official_exports/                ← 纳管的旧版 ChatExport 副本
```

### media/ 与 files/ 的分工

tdl 始终把所有下载写入 `media/`（它的断点续传状态依赖这个目录，拆分下载会破坏可恢复性）。每次构建时 TAK 会把**非媒体文档**（按扩展名判定：既不是图片、视频，也不是音频）移动到 `files/`，因此：

- 新库和 `1.1` 之前的旧库走的是同一条路径——旧库第一次构建时自动完成迁移，不需要重下任何文件；
- 归档解析同时读取 `media/` 与 `files/`，网页里的链接按实际位置记录（`files/xxx.zip`）；
- 迁移是幂等的：目标已存在且大小相同则跳过，同名不同内容时改名保留两者，**不会删除任何文件**；
- 语音、音乐属于媒体，留在 `media/`。

## 数据安全规则
TAK 在设计上有明确的数据安全边界：

- **已完成媒体永不删除**：判断依据是"实际存在的完整文件"，不信任下载器的中断状态；0 字节残留文件会自动清除后重新下载；
- **导入即快照**：每次导入的原始 `result.json` 都进入 `source/history/`，合并行为可回溯；
- **合并档案库时源库只读**：库合并、聊天抽取/复制都不会删除源数据；
- **删除聊天需二次确认**：必须进入危险确认页显式确认；
- **跨盘传输崩溃安全**：使用 `.tak-part` 临时文件，复制完整后才改为最终文件名；同名同大小的文件自动跳过，可反复续传；
- **tdl 卡死不自动强杀既有进程**：仅对本次启动的下载进程做看门狗管理，用户明确选择时才结束其他进程；
- **明确报告**：每次构建产出 `archive-report.json`，缺失媒体、缺失封面等都有精确清单，不会静默丢数据。

## 程序配置文件

| 路径 | 内容 |
|---|---|
| `%APPDATA%\TelegramArchiveKit\config.json` | 程序配置（当前档案库位置、下载设置、最近使用的库等） |
| `%USERPROFILE%\.tdl\` | tdl 的 Telegram 会话数据 |
| `%LOCALAPPDATA%\Programs\TelegramArchiveKit\` | 自动安装的 tdl / FFmpeg |

## 备份与迁移建议

- **整库备份**：档案库是自包含的，直接复制整个目录即可（`media/` 占绝大部分体积，`thumbs/` 可以不备份——重建网页时会重新生成）；
- **跨盘迁移**：优先使用程序内「档案库与存储 → 迁移」而非手动复制，可获得进度显示、断点续传与低 I/O 优先级；
- **快照回溯**：怀疑数据异常时，对比 `source/history/` 中的历史快照与当前 `source/result.json`。
