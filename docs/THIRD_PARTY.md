# 第三方组件与来源

本项目（Telegram Archive Kit，下称 TAK）本体为原创代码，基于 [MIT License](../LICENSE) 开源。本文档说明 TAK 依赖或参考的第三方项目及其许可证情况。

## 运行时依赖

### tdl（下载引擎）

- 仓库：<https://github.com/iyear/tdl>
- 上游许可证：**AGPL-3.0**
- 使用方式：TAK **不捆绑、不复制、不修改** tdl 的代码。tdl 作为独立的外部程序，在运行时由 TAK 从其官方 GitHub Release 自动下载安装（SHA-256 校验），并以子进程方式调用。TAK 与 tdl 之间仅通过命令行接口交互，属于独立的进程间通信，不构成代码层面的衍生。

### telegram-export-beautifier（网页美化主题，已归档）

- 仓库：<https://github.com/Kkwans/telegram-export-beautifier>（**已归档，停止维护**；最终版本 v3.2）
- 使用方式：TAK **内置**了该主题的完整版本（上游 commit `608ac73`，即 `app/src/assets/ui/beautifier-theme.css` / `.js`），构建档案库时由程序直接写入 `assets/beautifier/`，完全离线，不拉取任何线上资源。相较上游原文，仅新增了“无标签时仍显示标签导航入口并展示空状态”的补丁，其余样式与交互保持原样。
- 版权说明：上游仓库未声明开源许可证，内容版权归 Kkwans 所有；TAK 由同一作者开发并内置该主题，随 TAK 以 MIT 许可证分发。

### FFmpeg（媒体解码，可选）

- 来源：<https://www.gyan.dev/ffmpeg/builds/>（FFmpeg 官网推荐的 Windows 构建提供方）
- 使用方式：仅在需要生成视频封面/解码 HEIC/WebP 时，由 TAK 自动下载 `ffmpeg-release-essentials.zip`（附带官方 SHA-256 校验），仅解压 `bin/ffmpeg.exe` 安装到用户目录。也可手动安装。
- 上游许可证：FFmpeg 为 LGPL/GPL，具体取决于构建配置；TAK 仅以独立进程调用其可执行文件。

## 桌面客户端依赖

桌面端是独立模块（`app/src/desktop`），不进入终端版的零依赖构建：

- **Wails v3**（<https://github.com/wailsapp/wails/v3>，MIT）：Windows 原生窗口、WebView2 宿主、托盘与单实例。
- **React 19 / React DOM**（<https://react.dev>，MIT）：界面组件。
- **Vite**（<https://vite.dev>，MIT）与 **TypeScript**（<https://www.typescriptlang.org>，Apache-2.0）：前端构建与类型检查。
- **Lucide**（<https://lucide.dev>，ISC，含源自 Feather 的 MIT 部分）用于桌面端和档案库网页。运行 `app/src/desktop/frontend/scripts/archive-icons.cjs` 可从已安装的 lucide-react 生成离线图标，许可随 `theme-icons.js` 一并保留。
- **yet-another-react-lightbox**（<https://yet-another-react-lightbox.com>，MIT）：图片查看器的缩放、缩略图、全屏与键盘导航。
- **Vidstack**（<https://vidstack.io>，MIT）：视频/音频播放器的控制条、播放列表、倍速、画中画与全屏。
- **Microsoft Edge WebView2**：由 Windows 系统提供的运行时（Win11 自带；Win10 需单独安装），TAK 不打包其二进制。
- **Windows Pseudo Console（ConPTY）**：Windows 10 1809+ 系统 API，用于在应用内承载 tdl 的交互式登录；通过 Go 标准库 `syscall` 直接调用，无第三方代码。

### go-winio v0.6.2

网页部署通过 Windows 命名管道在桌面客户端与发布进程之间通信。该组件采用 MIT 许可证。

`	ext
The MIT License (MIT)

Copyright (c) 2015 Microsoft

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
``n
## 架构参考（仅参考，未使用代码）

- <https://github.com/rand0451/Telegram-Chat-Export-Viewer>
- <https://github.com/cnafateh/telegram-archive-viewer>
- <https://github.com/deathmaz/tg-export>

## TUI 技术选型说明

TAK 曾评估 [Bubble Tea / Bubbles](https://github.com/charmbracelet/bubbletea) 作为终端界面框架，最终未采用：TAK 的终端界面规模较小，直接使用 Windows VT 备用屏幕缓冲区与原生 `ReadConsoleInputW` 即可实现同等渲染模型，避免引入额外运行时依赖。因此 TAK 的 Go 模块**零第三方依赖**。

## 相关上游问题

- [iyear/tdl#1071](https://github.com/iyear/tdl/issues/1071)：Windows 下载可能长期停留在 0 B/s 且不报错。TAK 针对该问题实现了外层无进展看门狗与自适应重启策略，而非无限等待。
