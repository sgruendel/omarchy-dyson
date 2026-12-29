# Dyson HushJet for Omarchy

[![build](https://github.com/sgruendel/omarchy-dyson/actions/workflows/build.yaml/badge.svg)](https://github.com/sgruendel/omarchy-dyson/actions/workflows/build.yaml)
[![Coverage](https://img.shields.io/badge/Coverage-85.3%25-brightgreen)](https://github.com/sgruendel/omarchy-dyson/actions/workflows/build.yaml)

![The Dyson HushJet panel with particle readings, a 24-hour chart and fan controls](preview.png)

Air quality and fan control for the **Dyson HushJet Purifier Compact (HJ10)** in the Omarchy bar. It talks to the
purifier directly over your local network, without Home Assistant and without Dyson's cloud.

Not affiliated with or endorsed by Dyson.

## Requirements

- Omarchy 4.5 or later
- A Dyson HJ10 (product type 897) on the same network, set up in the MyDyson app
- A 64-bit x86 or ARM computer
- `secret-tool` with a running keyring, and `curl`; Omarchy ships them

Other Dyson models are not supported.

## Install

```bash
omarchy plugin add https://github.com/sgruendel/omarchy-dyson.git --enable
```

Then click the fan icon in the bar:

1. **Install** downloads the backend, a Go program of 8 MB, from this repository's GitHub release into the plugin's
   folder. It is only used if it matches the checksum in `backend.sha256`. Nothing is downloaded before you click.
2. **Sign in** opens a terminal and connects the plugin to your purifier.

After a plugin update, run `omarchy restart shell` to load the new version. The panel then asks you to install the
matching backend.

Signing in needs your MyDyson account **once**: email, password and the code Dyson emails you. It reads the purifier's
local password from your account, saves it in the keyring and tests the connection. Your MyDyson password is sent only
to Dyson and is never saved. The button runs `./dyson-backend login` in the plugin's folder,
`~/.config/omarchy/plugins/sgruendel.dyson`.

Setting up the purifier's Wi-Fi again changes its local password. The widget then asks you to sign in once more.

If your network blocks mDNS, give the purifier a fixed address in your router and run
`./dyson-backend login -host <ip>`. The plugin then always uses that address, on other networks too, where it could
belong to someone else's device. On a laptop, prefer mDNS.

## Use

| Where | Action |
| --- | --- |
| Bar, left click | Open the panel |
| Bar, middle click | Turn on or off |
| Bar, scroll | Change the speed while it is on |
| Panel keys | `←` `→` speed, `Space`/`p` power, `a` auto, `n` night mode, `r` refresh |

The bar shows PM2.5. Set `barMetric` to `speed` or `none` in the widget's settings to change that. The icon turns to the
alert color above 35 µg/m³, when the purifier reports a fault, or when you need to sign in. The chart's dashed line is
WHO's 24-hour guideline for PM2.5, 15 µg/m³.

For keybindings:

```bash
omarchy-shell sgruendel.dyson toggle   # the panel
omarchy-shell sgruendel.dyson power
omarchy-shell sgruendel.dyson auto
omarchy-shell sgruendel.dyson night
omarchy-shell sgruendel.dyson speed 5
```

`./dyson-backend status` prints the current state without changing anything.

## How it works

`Service.qml` runs one Go backend for all monitors. The backend finds the purifier over mDNS, keeps one MQTT connection
to it and exchanges JSON lines with the widget; see [docs/protocol.md](docs/protocol.md).

The purifier offers no encryption on the local network, so its local password and all commands cross your LAN in the
clear. That is how Dyson built it, and it affects every local integration. The backend never falls back to an earlier
address, so it sends the password only to a device that answers mDNS for the purifier's serial number, or to the address
you fixed with `-host`.

Private state is in `~/.local/state/sgruendel.dyson/`: `device.json` (serial, name, and the address if you fixed one)
and `history.json` (a day of PM2.5 and PM10 averages). Signing in to another purifier starts a new history.
If `history.json` cannot be read, the backend leaves it alone and keeps new readings only until it stops. Delete the
file and restart the shell to save them again.

## Remove

```bash
omarchy plugin remove sgruendel.dyson
secret-tool clear application omarchy-dyson
rm -r ~/.local/state/sgruendel.dyson
```

## Development

`make build` builds the backend, which needs Go 1.27 or later, and `./scripts/install-local.sh` installs the plugin from
a checkout.

`make check` runs the lints and tests, including the QML lint and plugin validation that need an Omarchy installation.
`make vuln` scans for known vulnerabilities. Tests use a fake purifier and never touch your network.

GitHub Actions runs the checks on every push to `main` and on pull requests. When the Go test coverage changes (not
counting the fake purifier), a bot commit on `main` updates the badge.

To release, set the version in `manifest.json`, run `make release` and commit both it and `backend.sha256`. Then push a
tag such as `v1.0.0`. The build is reproducible: GitHub Actions repeats it and only publishes files that match the
committed checksums. Until then, the panel cannot install the new version.

## Credits

The HJ10's protocol was measured and documented by
[jrmy-dev](https://github.com/jrmy-dev/smartthings-edge-drivers/blob/main/docs/protocols/dyson-hj10.md). The account
login follows [libdyson-rest](https://github.com/cmgrayb/libdyson-rest). The idea came from
[omarchy-dyson](https://github.com/AllStars101-sudo/omarchy-dyson), which supports many more models through Home
Assistant. No code is reused from these projects.

## License

[MIT](LICENSE)
