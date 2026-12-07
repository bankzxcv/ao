# `ao` for macOS

Build `ao` (Always On), a Go CLI that keeps a MacBook running for a timed session with the lid closed and no external display. Borrow Droppy’s visible countdown, one-command stop, and automatic cleanup. Start with Apple silicon and validate behavior on the target Mac before claiming compatibility. Apple’s supported closed-display setup uses external power, a display, and external input. The CLI targets use without the display. [Droppy guide](https://getdroppy.app/blog/keep-macbook-awake-lid-closed) · [Apple closed-display guidance](https://support.apple.com/en-us/102501)

## Commands

| Command | Behavior |
| --- | --- |
| `ao on` | Choose 1h, 4h, 8h, 12h, 24h, Forever, or Custom hours. With no terminal, use one hour. |
| `ao on --for 2h` | Start a two-hour session directly. Request administrator authorization. |
| `ao on --for forever` | Start without a timer. Power limits and reboot still end the session. |
| `ao on --for 30m --allow-battery` | Allow a timed session on battery. Restore sleep when charge reaches 15%. |
| `ao off` | End the session and verify that macOS reports the override cleared. Succeed if the CLI is already off. |
| `ao status` | Show the session, time remaining, macOS sleep override, and power source. No administrator access required. |
| `ao status --watch` | Refresh the same view once a second so it works as a terminal countdown. |
| `ao status --json` | Print one snapshot for scripts or a future shell prompt segment. |

Sessions use AC power by default and end when AC is unplugged. The first `ao on` installs a root-owned helper and a system LaunchDaemon with administrator approval. The helper checks sessions every 10 seconds and at boot. A session may run until the next check after expiry or a power change.

Example `ao status` during a session:

```text
ON   Lid-closed session · 1h 42m left
     Power  AC · 89% battery
     macOS  System-wide sleep override enabled by ao
```

Also show `OFF`, `ON OUTSIDE AO`, and `CHECK REQUIRED` for a mismatch or unavailable reading. `OFF` refers to the CLI session. Other active sleep assertions can still be summarized underneath. Report successful explicit `0`, explicit `1`, a missing field, and a failed read distinctly. The JSON snapshot should carry the session state, expiry, seconds remaining, system override reading, and power source.

## Install and try `ao`

Run these commands from the project directory:

```sh
go run . status
```

To make `ao` available from any directory for your user account, install it into `~/.local/bin`, which is already on your Mac’s zsh `PATH`:

```sh
mkdir -p "$HOME/.local/bin"
GOBIN="$HOME/.local/bin" go install .
ao status
```

Repeat the install command after editing the code. Use `ao help` for examples or `ao help status` for status options. Use `ao status --watch` for a live view and press Ctrl+C to close it.

Try a short session on AC from Terminal:

```sh
ao on --for 5m
ao status
ao off
```

Use `ao on --for 5m --allow-battery` to try it on battery. The watchdog and lifecycle have automated tests with simulated power readings. A real lid-closed test still requires running a session on the target Mac.

To remove the privileged helper, first run `ao off` and verify that the session has ended with `ao status`. Then unload the LaunchDaemon and remove its installed files:

```sh
sudo /bin/launchctl bootout system/local.ao.sleep-override
sudo /bin/rm /Library/LaunchDaemons/local.ao.sleep-override.plist /Library/PrivilegedHelperTools/local.ao.sleep-override
```

## Build order

1. **Read-only status.** Use Go’s `flag`, `os/exec`, and `encoding/json`. Read `/usr/bin/pmset -g` for `SleepDisabled`, `pmset -g batt` for power, and `pmset -g assertions` for current idle-sleep blockers. Use `exec.CommandContext` with timeouts and pass arguments directly. Capture representative output as parser fixtures. Apple’s source shows that `pmset` only prints the flag when the key exists. [Apple’s pmset source](https://github.com/apple-oss-distributions/PowerManagement/blob/main/pmset/pmset.m#L1102-L1117)
2. **Validate the lid-closed behavior on the target Mac.** At a desk on AC, with no external display, temporarily set `sudo /usr/bin/pmset -a disablesleep 1` and read it back. Verify that a local timestamp-writing process keeps running with the lid closed. Then clear the flag with `sudo /usr/bin/pmset -a disablesleep 0` and verify the result and a baseline lid-close run. Account for any other keep-awake apps when comparing the two runs. Check `pmset -g log` when diagnosing gaps. The flag is system-wide and persists. `caffeinate -i` covers idle sleep and can be used later for an optional lid-open `run` command. [Droppy guide](https://getdroppy.app/blog/keep-macbook-awake-lid-closed) · [Apple idle assertion documentation](https://developer.apple.com/documentation/iokit/kiopmassertiontypepreventuseridlesystemsleep)
3. **Add timed `on` and `off` with independent cleanup.** Install a small, root-owned Go helper and a system LaunchDaemon at fixed paths. Let the CLI invoke the helper via `sudo` for start and stop. The daemon periodically invokes the same helper to check expiry and AC power and runs a check at boot. Serialize changes with a lock. Atomically record the prior state, boot identifier, and expiry before changing the flag, then verify the new value with `pmset`. Recover an interrupted start from that record. End any session left over from a previous boot. Clear the record only after cleanup is verified, and keep retrying and reporting failures until the readback confirms cleanup. [Apple launchd guide](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html)
4. **Verify recovery on the target Mac.** Read live macOS state alongside the helper’s record. Use the session countdown and pending cleanup indicator to check expiry with Terminal closed, explicit `off`, unplugging power, reboot, and an interrupted start. Verify that uninstall restores a managed session before removing the helper.

Before enabling a session, confirm that the watchdog is loaded and that the initial flag reading is understood on the target macOS version. If `SleepDisabled` already reads `1` and the CLI has no session record, report that it was enabled externally and leave it alone. The macOS flag carries no owner information, so software changing it mid-session can still conflict with this CLI. Document `sudo /usr/bin/pmset -a disablesleep 0` as manual recovery for a confirmed override that needs to be cleared.

Start with `main.go`, `internal/power/` for command output and parsing, and `internal/session/` once the timed session is ready. The first checkpoint is `go run . status` returning useful output on this Mac. The first usable closed-lid release requires verified automatic cleanup.
