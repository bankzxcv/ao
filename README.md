# ao

`ao` is a Go CLI that keeps a MacBook awake with the lid closed. Choose a duration, check what macOS reports, and restore sleep with `ao off`.

## Install on a MacBook

Requires a MacBook running macOS. To install from source, use Go 1.22 or later. The commands below build and install `ao` for the current user without administrator access.

```sh
git clone --branch v0.1.0 https://github.com/bankzxcv/ao.git
cd ao
go test -buildvcs=false ./...
mkdir -p "$HOME/.local/bin"
GOBIN="$HOME/.local/bin" go install -buildvcs=false .
export PATH="$HOME/.local/bin:$PATH"
ao --version
ao status
```

Installation is verified when `ao --version` prints `ao 0.1.0` and `ao status` shows a live power reading. Add `$HOME/.local/bin` to your shell startup file if you want it available in future terminals. You can also install without cloning:

```sh
mkdir -p "$HOME/.local/bin"
GOBIN="$HOME/.local/bin" go install github.com/bankzxcv/ao@v0.1.0
"$HOME/.local/bin/ao" status
```

[GitHub Releases](https://github.com/bankzxcv/ao/releases) has macOS binaries and SHA-256 checksums. Choose `darwin_arm64` for an Apple silicon MacBook or `darwin_amd64` for an Intel MacBook. Extract the archive and copy `ao` to `~/.local/bin`.

## Use ao

| Command | Effect |
| --- | --- |
| `ao on` | Pick 1h, 4h, 8h, 12h, 24h, Forever, or Custom hours. Enter selects 1h. `q` cancels. |
| `ao on --for 4h` | Start a session directly. Go durations such as `30m` and `1h30m` work. |
| `ao on --for forever` | Start without a timer. The power policy and reboot still end the session. |
| `ao on --allow-battery` | Open the menu and permit battery use above 15%. |
| `ao status` | Show the session, countdown, power source, and macOS sleep state. |
| `ao status --watch` | Refresh the display until Ctrl+C. |
| `ao status --json` | Emit one snapshot for scripts. |
| `ao off` | End the `ao` session and restore sleep. |

Use `ao on --help` or `ao status --help` for the supported combinations. In Custom hours, enter a number such as `2.5`. When standard input is not a terminal, bare `ao on` defaults to 1h.

## Power and administrator access

`ao on` asks for administrator approval to install or update a root-owned helper and start the session. The helper checks expiry and power every 10 seconds. AC-only sessions end when the charger is disconnected. Sessions with `--allow-battery` end when the battery reaches 15%. A reboot ends any prior session.

The helper uses macOS’s system-wide `SleepDisabled` override. `ao on` refuses to take over an override already enabled outside `ao`. If `ao status` reports that cleanup is pending, use `ao off` to retry. The flag is undocumented and its lid-closed behavior should be verified on your MacBook. Keep a running MacBook on a ventilated surface.

For installation requests, verify with `ao --version` and `ao status`. Start a keep-awake session only when the request includes changing the MacBook’s sleep behavior. To remove the helper, see [uninstallation in PLAN.md](PLAN.md#install-and-try-ao).
