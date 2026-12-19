<p align="center"><img src="icon.png" width="110" alt="Keeper icon"></p>
<h1 align="center">Keeper</h1>
<p align="center">A simple backup program for Windows.<br>Tick the folders, choose a drive, press <b>Back up now</b>.</p>
<p align="center"><a href="https://github.com/Vakajank-cy/keeper/releases/latest"><b>Download Keeper.exe</b></a></p>

---

## What it does

- **Checks your folders** – Desktop, Documents, Downloads, Pictures, Music and Videos are listed with how much space
  they take (it finds them even when Windows keeps them in OneDrive). Add any other folder with **+ Add a folder**.
- **Shows your drives** – every disk and USB drive with its free space. USB drives and the Windows drive are marked.
- **Copies only what changed** – the first backup copies everything, the next ones only new and changed files, so they
  are fast.
- **Keeps old versions** – when a file changed, the older copy is moved to `_versions\<date>` instead of being
  overwritten.
- **Never deletes from the backup** – a file you delete on the computer by mistake is still in the backup.
- **Clear progress** – files and data copied, speed and time left. You can stop at any moment and continue later.
- **Automatic daily backup** – Windows starts Keeper at the time you choose. If the drive is not connected, it simply
  waits for the next day.
- **Skips junk** – temporary files, caches and `node_modules` (optional), the Recycle Bin and links that point to other
  folders.
- **Updates itself** from GitHub Releases. **Lithuanian, English and Russian.**

## Where the backup is

```
<drive>:\Keeper\<computer name>\C\Users\<you>\Documents\...      the files, same folders as on the computer
<drive>:\Keeper\<computer name>\_versions\2026-12-13_14-05\...   older copies of files that changed
<drive>:\Keeper\<computer name>\keeper-log.txt                   what every backup did
```

The backup is plain files and folders: to get something back, just open the folder (**Open the backup**) and copy the
file back. No special program is needed.

## Install

Download `Keeper.exe` from [Releases](https://github.com/Vakajank-cy/keeper/releases/latest) and run it. It needs the
Microsoft Edge WebView2 Runtime, which is already part of Windows 10 and 11. Keeper is not code-signed yet, so the
first time Windows may say **Windows protected your PC**: click **More info → Run anyway**.

Settings are kept in `%APPDATA%\Keeper`.

### Mac and Linux

The same release has `Keeper-x.y.z-mac-arm64.zip` (Apple chip) / `-mac-x64.zip` (Intel) and, for Linux, an `.AppImage` and `.deb` files (x64 and arm64). Keeper opens in its own window when Chrome, Edge, Chromium or Brave is installed, otherwise in your browser. USB and external disks show up under *Back up to*; the daily backup uses launchd on a Mac and cron on Linux. To update, download the new version from Releases.

## Build it yourself

```bash
go test ./...
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui -s -w" -o Keeper.exe .
```

Go 1.24, [go-webview2](https://github.com/wailsapp/go-webview2) (MIT) for the window and `golang.org/x/sys` (BSD).

## License

[MIT](LICENSE) © 2026 Vakaris Jonas Jankauskas
