# Hub

The PC's part of Hub, one place to see and control everything. The home screen itself runs on an
Umbrel, as the app **Hub** from [Adam's Apps](https://github.com/adm32/umbrel-app-store). This program
shows it how the PC is doing, the games and apps on its desktop, and its wallpaper, and opens games
or turns off the PC when asked. It also lets [Home Assistant](https://www.home-assistant.io) turn the
PC off, open programs, and pause or play whatever plays on the PC, for example with a voice command. If you allow it, a phone or tablet can also be the PC's
trackpad and keyboard, on the Umbrel's page `remote.html`.

## Install

1. On the PC, download `hub-setup.exe` from [Releases](../../releases) and open it. Windows doesn't
   know the program, so it may warn you: choose **More info > Run anyway**.
2. The hub's page opens in your browser. Under **Home Assistant**, press **Copy** to copy the key.
3. In Home Assistant, open **Settings > Devices & services > Add integration > ESPHome**, enter the
   host and port from the page, then paste the key.

To connect it to the Umbrel, open Hub there from this PC, choose **Settings > Connect this PC**, then
**Connect** on the page that opens.

The hub then starts with Windows. To open its page again, open **Hub** in the Start menu.

**Shut Down** and **Restart** wait 10 seconds, so you can still cancel them. They don't force programs to
close: if one has unsaved work, Windows asks you first and the PC stays on.

## In Home Assistant

- **Player**: a media player for whatever plays on the PC, in any program or browser, and its volume.
  Pausing pauses everything, and playing goes on with the same.
- **Now Playing** and **In Use**: the title of what plays, and whether somebody used the mouse, the
  keyboard or a player in the last five minutes.
- **Buttons**: Shut Down, Restart, Cancel Shutdown, Show Desktop, Show Windows (brings back what Show
  Desktop put away), Close Window (like its X, so it can still ask to save), and Game Mode if Squircle
  Home is installed.
- The action `esphome.<name>_open` opens a program, game or website by its `name`: anything in the
  Start menu, on the desktop or in Steam and Epic, or YouTube, Netflix, Google, Twitch, Prime Video,
  HBO Max and Disney+. With `search`, it searches there. A part of the name is enough if only one has it.
- The action `esphome.<name>_media` takes a `command` (play, pause, toggle, stop, next, previous, mute,
  unmute, volume_up, volume_down, or seconds to skip like +30 or -10) and an `app`, which can be empty.
  To play in a program that isn't open, it opens it first.

- The action `esphome.<name>_close` closes the program in `name`, like the X of its windows does. For a website it closes
  the page if that is in front.
- The action `esphome.<name>_watch` plays the best video that YouTube has for the words in `search`. With
  `long` as its `kind`, it looks for hours of it, like a fireplace or a playlist. With `yes` as
  `fullscreen`, the video fills the screen. What played before is paused.

If something isn't possible, the action fails with a sentence that says why.

## Security

- Home Assistant's connection is encrypted, and only works with the key. Windows Firewall only lets
  devices in the home network connect. It can open what is in the PC's own Start menu, a fixed list
  of websites, and videos of YouTube, never another address, file or command.
- The page only works on the PC itself, and other websites can't press its buttons.
- The connection to the Umbrel is encrypted with its own key, always starts from the PC, and can only
  open the apps and games in the PC's own list and press the buttons above.
- **Remote** is off until you turn it on, on the hub's page on the PC. While it is on, everyone who can
  log in to the Umbrel can move the mouse, type, and close windows on the PC. It has its own encrypted
  connection, with new keys every time. It can't touch programs that run as administrator, Windows'
  permission prompts, or a locked PC, and what is typed is never written down.
- Programs on the PC, like its desktop, can read the batteries, lights, plugs and the Umbrel's numbers
  at `http://127.0.0.1:47600/api/home`, and switch the lights and plugs that Hub shows, also with a colour and brightness. Websites can't,
  and there is no key in it. The hub only sends these while something asks.
- The keys stay in `%APPDATA%\Hub\settings.json`.

## Adding a module

A module has a name and actions. Write a function that returns one, like `pcModule` in `pc.go`, and
add it to `modules()` in `module.go`. It then shows up as a card on the page, and its actions as
buttons in Home Assistant.

Passwords and keys belong in the settings folder on the PC, never in this repository.

## Development

It is written in Go. GitHub tests every push on Windows, including the installer, see
`.github/workflows/build.yml`. Pushing a tag like `v1.2.3` also publishes a release.

| File | What it does |
|---|---|
| `main.go` | Starts everything |
| `module.go` | What a module is, and the list of modules |
| `pc.go`, `system_windows.go` | The PC module |
| `device.go` | The connection to Home Assistant, using the protocol of ESPHome devices |
| `link.go` | The connection to the Umbrel. Its `report` and `answer` match `src/hub/pc.go` there |
| `remote.go`, `stream.go` | The remote and its connection. `stream.go` is the same file in `src/hub` there |
| `input_windows.go` | Moves the mouse, types, and closes windows |
| `apps.go`, `programs_windows.go` | Finds games and apps: desktop shortcuts, Steam, Epic, and the Start menu |
| `player.go`, `player_windows.go` | What plays on the PC, and its volume |
| `voice.go`, `youtube.go` | The actions for voice commands, the websites they can open, and how the best video is found |
| `computer.go`, `computer_windows.go` | Processor, graphics card, drives, icons, wallpaper, Tailscale |
| `pretend.go` | A pretend PC for tests |
| `page.go`, `web/index.html` | The page |
| `settings.go` | The key, created on the first start |
| `hub.iss` | The installer |

## License

[Apache License 2.0](LICENSE.md)
