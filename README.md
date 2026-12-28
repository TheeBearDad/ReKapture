<p align="center"><img src="winres/icon.png" width="112" alt="ReKapture logo"></p>

<h1 align="center">ReKapture</h1>
<p align="center">Free Instant Replay and recording for NVIDIA GPUs, with every setting unlocked.</p>

ReKapture records your games with your NVIDIA GPU's built-in video encoder (NVENC), the same chip the NVIDIA App uses, so it barely touches your frame rate. It follows whatever game you're playing, puts Discord voice on its own track, and gets clips into Discord in a couple of clicks.

## Download

Get the latest version from **[Releases](../../releases/latest)**:

- **ReKapture-Setup-x.y.z.exe**: the installer (recommended). ReKapture updates itself after that.
- **ReKapture-Portable-x.y.z.zip**: no install. Unzip it anywhere you can write to, like Documents or a USB stick. It also updates itself.

Windows may say "Windows protected your PC" because ReKapture isn't code-signed. Click **More info**, then **Run anyway**.

**Needs:** Windows 10 (version 2004 or newer) or Windows 11, 64-bit, and an NVIDIA GTX 10-series or newer GPU with a current driver.

## Features

- **Instant Replay.** Keeps the last few minutes (up to 20) and saves them with one hotkey (Alt+Shift+F10). It can run all the time, or only while you're playing a game.
- **Follows your game.** Notices when a game starts (Steam, Epic, Xbox, GOG, EA, Ubisoft, Riot, or anything full screen) and records just its window, so notifications and your other monitors stay out. Clips are sorted into a folder per game.
- **Every setting unlocked.** Resolution, aspect ratio (including 9:16 vertical), 30–240 fps, H.264, HEVC or AV1, bitrate up to 300 Mbps, and every NVENC preset.
- **Smart audio.** Game audio, Discord and your mic can each go on their own track, with an everything-mixed track first so clips play right anywhere. You can also leave Discord out entirely.
- **Screenshots.** Alt+Shift+F1 (or a controller button combo) saves a full-resolution PNG or JPG of exactly what's on your screen, game effects and other apps' overlays included.
- **Performance page.** Live GPU, CPU and memory readings with graphs of highs and lows, plus what ReKapture itself uses. Sensors are read only while the page is open.
- **Performance overlay.** FPS, frame times, GPU and CPU clock, temperature, power and usage, and memory, in a corner over your game. Simple, Medium or Detailed layouts, and an editor for row order, fonts, colors and hot limits. No injection or hooks: FPS from Intel PresentMon (Windows event tracing), GPU from NVML, CPU temperature and power from HWiNFO or LibreHardwareMonitor when running.
- **Screen switching.** Notices when you change screens (TV ↔ ultrawide), asks once what to record at, and remembers it per screen. Sizes too big for the codec are scaled down instead of failing.
- **Blocked apps.** Programs ReKapture never captures: while one is in front, capture stops and the replay buffer is thrown away.
- **Quick bar.** Optional on-screen Save replay, Screenshot and Record buttons that stay invisible until you hover, pin with a right-click and drag anywhere. Steps aside while anti-cheat runs.
- **Built-in editor.** Trim to the exact frame and change each track's volume.
- **Discord sharing.** Copy a clip sized to fit your upload limit and paste it into any chat, or post it straight to a channel.
- **Automatic updates** from this page, each one checked against its SHA-256 before it installs.
- **Safe with anti-cheat.** ReKapture never reads or injects into game processes. It uses Windows' own capture, like OBS.

## Building from source

See [BUILDING.txt](BUILDING.txt). In short: Go 1.24+, a BtbN FFmpeg master LGPL build, and NSIS for the installer. `scripts/build-release.sh` builds a complete release.

## Credits

Video encoding by [FFmpeg](https://ffmpeg.org) (LGPL v2.1+), from [BtbN/FFmpeg-Builds](https://github.com/BtbN/FFmpeg-Builds).

ReKapture is an independent project. It is not affiliated with or endorsed by NVIDIA. NVIDIA, GeForce and NVENC are trademarks of NVIDIA Corporation.
