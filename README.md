<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo/quill-dark.svg">
  <img src="assets/logo/quill.svg" alt="Quill logo: a cursor arrow shaped like a capital A, inside a keycap" width="96">
</picture>

# Quill

[![CI](https://github.com/smalik2811/quill/actions/workflows/ci.yml/badge.svg)](https://github.com/smalik2811/quill/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](https://www.gnu.org/licenses/gpl-3.0)

**Control the mouse with your keyboard on Linux, without leaving the home row.**

Press <kbd>CapsLock</kbd> and your keyboard becomes a mouse: <kbd>H</kbd> <kbd>J</kbd> <kbd>K</kbd> <kbd>L</kbd> move the pointer, and nearby keys click, scroll and zoom. Press it again to type.

[![The pointer saves a file, scrolls a page and drags a letter into a folder, while the keys being pressed light up](assets/demo.gif)](https://smalik2811.github.io/quill/)

**[Try it in your browser](https://smalik2811.github.io/quill/)**, without installing anything.

Quill is made for and tested on [Omarchy](https://omarchy.org) (Arch Linux with Hyprland).

> [!IMPORTANT]
> **Quill only runs on x86 PCs for now**, which have a 64-bit Intel or AMD processor (`amd64`). It does not run on Omarchy's ARM, Snapdragon or Apple Silicon versions yet.

## Contents

- [Features](#features)
- [Installing](#installing)
- [Keys](#keys)
- [Settings](#settings)
- [Managing Quill](#managing-quill)
- [Limitations](#limitations)
- [How it works](#how-it-works)
- [Development](#development)
- [Feedback](#feedback)
- [License](#license)

## Features

- **Vim-style movement** in 8 directions, with clicks, scrolling, zooming and back/forward on nearby keys.
- **Smooth acceleration**: slow at first for small targets, then fast enough to cross the screen. Hold <kbd>A</kbd> for accurate movement at a slow, steady speed.
- **Fits your screen**: the speed adapts to the monitor's size and scaling, and drops near the edges so you don't overshoot.
- **Shortcuts keep working**: <kbd>Super</kbd>, <kbd>Ctrl</kbd>, <kbd>Alt</kbd> and <kbd>Shift</kbd> combinations work in pointer mode too.
- **Returns to typing by itself** after 10 seconds without a key press.
- **Easy to adjust**: change the keys, the timeout, the speed and the keyboard without restarting.
- **Shows its mode** where you are looking: the mouse pointer is visible in pointer mode and hidden while you type. The Omarchy bar shows it too.
- **Light**: about 0.1 ms of delay per key, measured on a laptop, and strict CPU and memory limits.

## Installing

For x86 PCs only. To check yours, run `uname -m`: it should print `x86_64`.

### From a release

```bash
curl -fLO https://github.com/smalik2811/quill/releases/latest/download/quill-linux-amd64.tar.gz
curl -fLO https://github.com/smalik2811/quill/releases/latest/download/quill-linux-amd64.tar.gz.sha256
sha256sum -c quill-linux-amd64.tar.gz.sha256
tar -xzf quill-linux-amd64.tar.gz
sudo ./quill install
quill status
```

### From source

This needs Go 1.26 or newer.

```bash
git clone https://github.com/smalik2811/quill.git
cd quill
make build
sudo ./build/quill install
quill status
```

### What the installer does

Quill starts right away, and at every boot. The installer:

- copies the program to `/usr/local/bin/quill`, so that `quill` works as a command for every user
- creates a `quill` system user without special privileges, so your own account never needs access to raw keyboard input
- gives that user access to `/dev/input/event*` and `/dev/uinput`
- sets up `quill.service`, a sandboxed system service that keeps its state in `/var/lib/quill`
- sets up `quill-session.service`, which lets the service reach your Hyprland session at each login
- adds the mode widget to the Omarchy bar of logged-in users, unless you pass `--no-widget`

It needs systemd, `setfacl` (package `acl`), and an account that can use `sudo`.

> **Session access:** `quill-session.service` starts with `graphical-session.target`. If your Hyprland setup does not start that target (for example, without uwsm), run `quill grant-session` when Hyprland starts. Without it the pointer still works, but it follows your own mouse settings, and does not adapt to the screen or slow down near its edges.

> **Security:** the service reads every keystroke, and can type and use Hyprland's socket, so it can act as the logged-in user. The sandbox gives it no network access.

## Keys

These are the defaults. You can [change them](#keys-and-timeout).

| Key | Action |
|:---|:---|
| <kbd>CapsLock</kbd> | Switch between keyboard and pointer mode, when released |

In pointer mode:

| Key | Action |
|:---|:---|
| <kbd>H</kbd> <kbd>J</kbd> <kbd>K</kbd> <kbd>L</kbd> | Move left, down, up, right. Hold two to move diagonally. |
| <kbd>A</kbd> (hold) | Accurate: move at a slow, steady speed. Called `precise` in the config file. |
| <kbd>N</kbd> or <kbd>E</kbd> | Left click |
| <kbd>M</kbd> or <kbd>R</kbd> | Right click |
| <kbd>S</kbd> + <kbd>H</kbd> <kbd>J</kbd> <kbd>K</kbd> <kbd>L</kbd> | Scroll left, down, up, right |
| <kbd>Z</kbd> + <kbd>J</kbd> | Zoom in |
| <kbd>Z</kbd> + <kbd>K</kbd> | Zoom out |
| <kbd>Q</kbd> | Back, in browsers and file managers |
| <kbd>W</kbd> | Forward |

To drag or select, hold a click key while moving. <kbd>E</kbd> and <kbd>R</kbd> are there for this: your left hand holds the button while your right hand moves. Middle click has no key by default.

The other letters do nothing in pointer mode, so you can't type by accident. All other keys work as usual, and so do letters pressed together with <kbd>Super</kbd>, <kbd>Ctrl</kbd>, <kbd>Alt</kbd> or <kbd>Shift</kbd>.

## Settings

None of these need `sudo` or a restart, and all of them are remembered.

### Pointer speed

```bash
quill speed         # show it
quill speed 120     # a little faster; 100 is normal
```

You can choose from 10 to 160. Your other mice keep their own speed. This needs Hyprland configured in Lua, as Omarchy does.

### Keyboard

Quill uses one keyboard at a time. If you have several, by cable or Bluetooth, choose one by clicking the bar widget or with:

```bash
quill keyboard                 # list them
quill keyboard select 2        # use number 2
quill keyboard select auto     # let Quill decide
```

If the chosen keyboard is disconnected, Quill uses another one and switches back when it returns. Your other keyboards type normally, but <kbd>CapsLock</kbd> on them does not switch modes.

### Keys and timeout

```bash
quill config edit
```

This creates `~/.config/quill/config.toml` with the defaults, opens it in your editor, and applies it when you close the editor. If the file has a mistake, Quill explains it and keeps the settings it had.

```toml
timeout = 30           # seconds until keyboard mode returns; 0 = never
hide_pointer = false   # keep the mouse pointer visible in keyboard mode

[move]
left = ["h", "left"]   # several keys can do the same thing

[click]
middle = ["space"]     # [] turns an action off
```

| Command | What it does |
|:---|:---|
| `quill config init` | Create the file without opening it |
| `quill config check` | Look for mistakes without applying |
| `quill config apply [file]` | Apply your file, or another one |
| `quill config show` | Print the settings in use |
| `quill config reset` | Go back to the defaults, keeping your file |
| `quill config keys` | List the key names |

The service keeps its own copy, so if you edit the file yourself, run `quill config apply` afterwards.

### Mouse pointer

The mouse pointer shows the mode, also in full screen: if you can see it, you are in pointer mode. In keyboard mode, a touchpad or mouse brings it back until your next key press. When you enter pointer mode, it can take up to half a second to appear, unless you move it first.

Quill does this by changing Hyprland's `cursor:hide_on_key_press` while it runs, and puts your own value back when it stops. This needs Hyprland configured in Lua, as Omarchy does. To turn it off, set `hide_pointer = false`.

### Bar widget

The widget shows an outlined square in keyboard mode and an outlined triangle in pointer mode, and hides while Quill is not running. Click it to choose a keyboard. Users who were not logged in during the installation can add it themselves:

```bash
quill widget install
quill widget remove
```

Other programs can read the mode from `/run/quill/mode`: `keyboard`, `pointer` or `off`, padded with spaces.

## Managing Quill

| Command | What it does |
|:---|:---|
| `quill status` | Show whether Quill is running, and what to do if it is not |
| `sudo quill stop` | Stop it until the next boot |
| `sudo quill start` | Start it again |
| `quill version` | Print the version |
| `quill report` | Print a crash report that is safe to share |
| `quill help` | List all commands |

Logs are in `journalctl -u quill.service`.

### Upgrading

Download and unpack the new version, or build it. Then, from its folder:

```bash
./quill upgrade --dry-run    # only show what would change
sudo ./quill upgrade
```

If you built it from source, use `./build/quill` instead.

This replaces only what changed and keeps your settings. If the new version does not keep running, the previous one is put back. If your keys do not work with the new version, it asks whether to use the defaults or stop.

To customize the service, use `sudo systemctl edit quill`, because upgrades replace changes made directly to its file.

### Uninstalling

```bash
sudo quill uninstall           # keeps the quill user and /var/lib/quill
sudo quill uninstall --purge   # removes those too
```

### If Quill crashes

If it crashes 5 times within 2 minutes, the service stops trying, and your keyboard types normally. `quill status` tells you when this has happened, and `sudo quill start` tries again.

`quill report` prints where Quill crashed and your system versions, for you to read and paste into an issue. It leaves out keys, device names, user names and file paths, and sends nothing. Please share this rather than the raw system log, where a crash trace may contain a key you pressed.

## Limitations

**Some keys may not work together.** Many laptop keyboards can't report certain groups of three or more keys and drop the last one. Quill never receives that key, so it can't make up for it. On one laptop, for example, holding <kbd>A</kbd> with <kbd>H</kbd> and <kbd>J</kbd> does not move down and left, while the other diagonals work.

If this happens to you, add a second key for the action with `quill config edit`, and try a few until one works:

```toml
[hold]
precise = ["a", "d"]
```

## How it works

```
              Your keyboard (/dev/input/event*)
                             │
                             ▼
                     ┌──────────────┐
                     │ Quill router │
                     └───────┬──────┘
              ┌──────────────┴──────────────┐
              │                             │
        keyboard mode,                pointer mode
        and shortcuts                       │
              │                             │
              ▼                             ▼
     ┌────────────────┐             ┌───────────────┐
     │ Quill Keyboard │             │ Quill Pointer │
     └────────────────┘             └───────────────┘
              └──────────────┬──────────────┘
                             ▼
                          Hyprland
```

Quill takes over your keyboard through the Linux input system (`evdev`) and creates two virtual devices (`uinput`): a copy of your keyboard, and a mouse. Each key goes to one or the other. When the mode changes, held keys are released first, so none get stuck.

Hyprland tells Quill the size of the screen and the position of the pointer. Quill also turns off Hyprland's own acceleration for its pointer, so that the two do not add up.

### Acceleration

The longer you hold a movement key, the faster the pointer goes:

$$v(t) = v_0 + (v_{\max} - v_0) \cdot \left(1 - e^{-(t/\tau)^2}\right)$$

It starts at $v_0 = 60$ units per second and approaches $v_{\max} = 2000$, with $\tau = 650$ ms. A unit is about a pixel on a 1920-pixel-wide screen, before the [speed setting](#pointer-speed).

| Held for | Speed (units/s) |
|---:|---:|
| 0 ms | 60 |
| 150 ms | 160 |
| 300 ms | 430 |
| 530 ms | 1000 |
| 1000 ms | 1820 |

Horizontal and vertical movement accelerate separately, so a direction added while you are already moving starts slowly. Accurate movement (<kbd>A</kbd>) stays at 35 units per second. Movement is updated 100 times per second, whatever your keyboard's repeat rate is.

`make plot` draws the curve in the terminal and writes an interactive version to `curve.html`.

### Resource limits

The service can use at most 25% of one CPU core in total, spread over 2 cores, and 64 MB of memory. Constant pointer movement uses about 2% of a core and 10 MB. The limits are in [`quill.service`](packaging/quill.service).

## Development

### Running without installing

If the service is installed, stop it first with `sudo quill stop`.

```bash
make build
sudo ./build/quill run
```

Run this way, Quill keeps to 2 cores and aims to stay under 48 MB, but nothing caps its CPU use. To add the service's limits:

```bash
sudo systemd-run --scope -p CPUQuota=25% -p CPUQuotaPeriodSec=10ms -p MemoryMax=64M -p MemorySwapMax=0 ./build/quill run
```

### Testing

```bash
go test ./...    # unit and integration tests
make e2e         # the real program with fake keyboards, about 20 seconds
make vuln        # known vulnerabilities in Go and the libraries
make bench       # speed of the code itself
make keydelay    # delay Quill adds to each key, about 30 seconds
```

`make e2e` and `make keydelay` ask for `sudo` to create fake keyboards. They leave your own keyboard and the installed service alone, so you can keep working.

### Releasing

`release` is the main branch. It only changes through pull requests, which only the owner can merge. Each needs passing tests, a clean vulnerability scan, a proper title and description, and one label that decides what merging publishes:

| Label | For | From 0.1.0 |
|:---|:---|:---|
| `patch` | Bug fixes | 0.1.1 |
| `minor` | New features | 0.2.0 |
| `major` | Changes that break existing setups | 1.0.0 |
| `no-release` | Nothing for users, such as docs or tests | - |

After the merge, the checks run again. If they pass, the workflow raises the latest release's version, tags the commit, and publishes a GitHub release with the program attached. `make package` builds the same file locally.

`make build` takes the version from the latest release tag. [`version.txt`](internal/version/version.txt) is only used where there are no tags.

### Packaging

Distribution packages should ship the files in [`packaging/`](packaging/) directly instead of calling `quill install`. The units expect the program at `/usr/local/bin/quill`; change that path to match the package.

## Feedback

Suggestions, ideas and bug reports are welcome: please [open an issue](https://github.com/smalik2811/quill/issues/new/choose). Report security problems [privately](https://github.com/smalik2811/quill/security/advisories/new) instead. Code contributions and pull requests are not accepted at the moment.

## License

Quill is licensed under the GNU General Public License v3.0. See [LICENSE](LICENSE).

The mouse pointer on the website is [Bibata Modern Ice](https://github.com/ful1e5/Bibata_Cursor) by Abdulkaiz Khatri, under the GPL v3 or later.
