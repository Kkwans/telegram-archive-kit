<div align="center">

# Telegram Archive Kit

**Keep your Telegram chats, photos, videos and files in a library you can search offline.**

[Download for Windows x64](https://github.com/Kkwans/telegram-archive-kit/releases/latest) · [Quick start](#quick-start) · [Documentation](docs/README.md) · [Changelog](CHANGELOG.md) · [简体中文](README.md)

</div>

Telegram Archive Kit (TAK) archives chats from your Telegram account and imports existing Telegram Desktop exports. Save a conversation once, then fetch new messages or fill in missing media as needed. Open `index.html` in the library folder to browse the archive without a connection.

![Home screen with chat and message counts, storage, media types and recent activity](docs/images/desktop-home.jpg)

> Screenshots use sample data. Archive only content you have permission to keep. Protect your library and login sessions.

## Quick start

1. Under **Assets** on the [latest release](https://github.com/Kkwans/telegram-archive-kit/releases/latest), download the file ending in `_windows-x64.zip`. Extract the entire archive and run `TelegramArchiveKit.exe`. The ZIP also includes `TelegramArchiveKit-Console.exe`.
2. Choose a folder for your library, preferably separate from the program files. To reuse an existing library, select the folder containing `library.json`.
3. Pick the starting point that matches your data. Try a small chat first and check the result before starting a batch.

| What you have | Where to start in the Chinese interface | Next step |
| --- | --- | --- |
| A Telegram account | Sign in under **账号管理** using a QR code or verification code | Select chats, groups or channels under **在线聊天** and confirm the preview |
| A Telegram Desktop JSON export | Home → **导入 result.json** | Select the machine-readable export and download any missing media you need |
| An official export with `messages.html` and media folders | **档案管理 → 导入官方 ChatExport** | Select one export folder or the parent of several, then choose how to store the files |
| An existing TAK library | Switch libraries in **档案管理** | Browse local chats or use **更新全部聊天** on the home screen to fetch updates |

Follow the task under **任务中心**. Open **聊天详情** to inspect the local chat or **打开档案库网页** to browse it in your browser.

**Requirements** — Windows 10 or 11 x64 with Microsoft Edge WebView2 Runtime. Signing in, fetching messages and downloading missing files require network access. You can read the generated pages offline with the desktop app closed.

<details>
<summary>How do I verify the ZIP?</summary>

Download the matching `.sha256` file. Run this in PowerShell and compare the result with the first field in the checksum file.

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath (Read-Host "Path to the ZIP file")
```

</details>

## Updating a library

- **New messages** — Under **在线聊天**, filter by **本地已有** to find existing archives. Check the chat ID if two chats have the same name. TAK identifies the archive by chat ID and merges messages by message ID within that chat.
- **Missing files** — A chat can have all its messages and still be missing files. Run a media check from the local chat. TAK compares the message data with files on disk. Downloading a missing file requires access to the original message.
- **Scheduled sync** — Go to **任务中心 → 同步计划 → 新建计划**. Choose chats, a daily or weekly schedule, and either messages alone or selected media types. For new chats, start with the last 30 days, only new messages, or the entire history. Keep TAK running with the account and library available when the schedule is due.

## Tracking downloads

![Task details showing current speed, data transferred, media types, concurrency and individual files](docs/images/desktop-task-detail.jpg)

Preparation shows the current step and, when available, an estimate based on the number of items processed. Download progress is tracked separately. The built-in downloader supports resumable transfers. A tdl compatibility mode is also available.

**正在下载** shows file sizes, progress, speed and estimated time remaining. **最近完成** shows the message ID, average speed and duration, including milliseconds for small files. Select **全部记录** to see more. The full speed chart preserves interval averages and peaks for long tasks.

![Active and completed transfers in the dark theme](docs/images/desktop-transfers.jpg)

Task information includes the start time and elapsed time. After completion, it shows the end time and result. Batch tasks link to individual chats.

| Situation | What to do |
| --- | --- |
| A transfer paused or lost its connection | Keep the library and partial files in place. Resume from the task when the connection returns. |
| Some files failed, were skipped, or the task stopped | Let the archive update finish. Review the available files and retry missing ones as needed. |
| A downloaded file or video cover is missing from the page | Check the task for warnings. Make sure FFmpeg is available for video covers, then select **重建网页** or **档案管理 → 重建全部网页**. |
| A historical task cannot open its chat | Switch back to the library where the task ran and check whether the chat or child task still exists. |

## Reading and sharing

![Prism Archive showing a sample conversation and photo group](docs/images/web-archive.jpg)

Use the menu next to **打开档案库网页** or open one of the files in the library root. All three views share the same messages and media.

| View | Local entry | Best for |
| --- | --- | --- |
| Classic · Prism Archive | `index.html` | The original layout with full-text search and date navigation |
| Timeline · 映序 | `reader.html` | Browse large photos, videos and albums in conversation order. Jump from thumbnails to messages, manage favorites across chats and revisit recent views |
| Gallery · 拾光 | `gallery.html` | Browse the media grid, search captions, filenames or message IDs and jump to the original message |

Both views share a lightbox with a filmstrip, captions, slideshow controls and downloads. Favorites are shared in the same browser at the same library address.

- **On a phone or tablet** — Under **网页部署**, select one or more views, choose the default, and start the service on a LAN interface or Tailscale. Select a view to copy its link or scan its QR code. All views share the same port and chat selection. **Gallery still allows access to original messages.** Keep the host running and limit access to trusted devices.
- **On a NAS** — Use an SMB / UNC path or a configured remote connection. Reconnect an offline share before updating or rebuilding the archive.

## Optional proxy

If you need a separate connection for TAK, add a profile under **网络代理**, select a node and check the connection. Available strategies include failover, automatic selection and load balancing.

![Proxy panel showing the selected connection, routing strategy and node latency](docs/images/desktop-proxy.jpg)

In the sidebar, select the node name to switch nodes, the transfer rates to see traffic, or the latency reading to measure again without leaving the page. Each region has its own tooltip.

## Backup and upgrades

**Check how you imported your media.** For official exports, **纳管** moves files into the library, **复制** makes a separate copy, and **引用原目录** keeps using the original location. Back up referenced folders separately and keep their paths stable.

- **Back up** the entire library after tasks finish and the app closes. The web pages depend on `chats/`, `assets/` and other files alongside `index.html`.
- **Upgrade** by extracting the new ZIP into a separate folder and opening your existing library. Check for portable data inside the old program folder before removing it. Rebuild the pages to apply updated web templates.
- **Migrate** by checking messages and media in the copy before retiring the original. Avoid simultaneous writes from multiple instances.

## Documentation and feedback

[Documentation index](docs/README.md) · [Usage](docs/USAGE.md) · [Data layout](docs/DATA_FORMAT.md) · [Troubleshooting](docs/TROUBLESHOOTING.md) · [Report an issue](https://github.com/Kkwans/telegram-archive-kit/issues)

Detailed guides are maintained in Chinese. Include steps, expected behavior, observed results and relevant redacted logs in reports. Never attach private archives, login sessions, verification codes, subscription URLs or unredacted chats.

### Building from source

Install Git, Python, Go, Node.js and npm on Windows. Check the [core](https://github.com/Kkwans/telegram-archive-kit/blob/main/app/src/go.mod) and [desktop](https://github.com/Kkwans/telegram-archive-kit/blob/main/app/src/desktop/go.mod) modules for Go toolchain requirements.

```powershell
git clone https://github.com/Kkwans/telegram-archive-kit.git
cd telegram-archive-kit
python scripts/build_windows.py --target all --zip
```

The script runs core tests, Go vet, the frontend build and Windows executable checks. It writes both executables to the repository root and the ZIP and SHA-256 file to `dist/`. Run `go test ./...` in `app/src/desktop` and `npm test` in its `frontend` folder for the additional desktop and UI tests.

Released under the [MIT License](LICENSE). Thanks to [gotd](https://github.com/gotd/td), [tdl](https://github.com/iyear/tdl), [Mihomo](https://github.com/MetaCubeX/mihomo), [Wails](https://wails.io) and [telegram-export-beautifier](https://github.com/Kkwans/telegram-export-beautifier). See [third-party components](docs/THIRD_PARTY.md) for credits and license information.
