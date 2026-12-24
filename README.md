# Hub

A small program for a Windows PC. Today it lets [Home Assistant](https://www.home-assistant.io) turn
the PC off, for example with a voice command. It is also the start of one place to control everything
from: each thing it can control is a module, and the PC is the first one.

## Install

1. On the PC, download `hub-setup.exe` from [Releases](../../releases) and open it. Windows doesn't
   know the program, so it may warn you: choose **More info > Run anyway**.
2. The hub's page opens in your browser. Under **Home Assistant**, press **Copy** to copy the key.
3. In Home Assistant, open **Settings > Devices & services > Add integration > ESPHome**, enter the
   host and port from the page, then paste the key.

The hub then starts with Windows. To open its page again, open **Hub** in the Start menu.

**Shut Down** waits 10 seconds, so you can still cancel it. It doesn't force programs to close: if one
has unsaved work, Windows asks you first and the PC stays on.

## Security

- Home Assistant's connection is encrypted, and only works with the key. Windows Firewall only lets
  devices in the home network connect.
- The page only works on the PC itself, and other websites can't press its buttons.
- The key stays in `%APPDATA%\Hub\settings.json`.

## Adding a module

A module has a name and actions. Write a function that returns one, like `pcModule` in `pc.go`, and
add it to `modules()` in `module.go`. It then shows up as a card on the page, and its actions as
buttons in Home Assistant.

Ideas for later:

- **Room:** the lights, TV and plugs from Home Assistant.
- **Websites:** the dashboards that already run on the home server, like visitors and bookings.
  These need cards that show numbers and links, which modules can't do yet.
- **Phone and tablet:** the page only works on the PC for now. Opening it on other devices needs a
  sign-in first.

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
| `page.go`, `web/index.html` | The page |
| `settings.go` | The key, created on the first start |
| `hub.iss` | The installer |

## License

[Apache License 2.0](LICENSE.md)
