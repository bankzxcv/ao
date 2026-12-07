package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bankzxcv/ao/internal/power"
	"github.com/bankzxcv/ao/internal/session"
)

const version = "0.1.0"

const helpText = `ao (Always On) — start, stop, and check Mac keep-awake sessions

Usage: ao <command> [options]

Session controls
  ao on                            Choose a duration (AC power by default)
  ao on --for 30m                   Set the duration (also 2h or 1h30m)
  ao on --for forever              Start without a time limit
  ao on --for 30m --allow-battery   Allow a battery session above 15%
  ao off                           End the session and restore sleep

Status
  ao status          Show power source, battery, and sleep assertions
  ao status --watch  Refresh every second until Ctrl+C
  ao status --json   Print a single snapshot for scripts
  ao help on         Show start options and power requirements
  ao help status     Show status options
  ao --version       Show the installed version

macOS manual controls
  sudo /usr/bin/pmset -a disablesleep 1   Enable the system-wide sleep override
  sudo /usr/bin/pmset -a disablesleep 0   Clear the system-wide sleep override

  The manual override has no timer and persists until cleared.
  Run ao status to inspect the current setting.`

const onUsage = "Usage: ao on [--for DURATION|forever] [--allow-battery]"

const onHelp = onUsage + `

Choose 1h, 4h, 8h, 12h, 24h, Forever, or Custom hours in the terminal menu.
The first run installs a background helper with administrator approval.

Options
  --for VALUE      Skip the menu (e.g. 30m, 1h30m, or forever)
  --allow-battery  Allow battery power above 15%; restore sleep at 15%
  -h, --help       Show this help

Without a terminal, the default duration is 1h. Forever has no timer;
ao off, power limits, and reboot still end the session.
Run ao status to see the time remaining or ao off to end it early.`

const offHelp = "Usage: ao off\n\nEnd an ao session and restore normal macOS sleep behavior."

const statusUsage = "Usage: ao status [--watch | --json]"

const statusHelp = statusUsage + `

Show the power source, battery level, macOS sleep override, and
processes holding idle-sleep assertions.

Options:
  --watch     Refresh every second until Ctrl+C
  --json      Print a single JSON snapshot
  -h, --help  Show this help

Choose either --watch or --json for a single invocation.`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:])
	cancel()
	os.Exit(code)
}

func run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		args = []string{"help"}
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprintln(os.Stdout, helpText)
		return 0
	case "--version":
		fmt.Fprintln(os.Stdout, "ao "+version)
		return 0
	case "help":
		switch {
		case len(args) == 1:
			fmt.Fprintln(os.Stdout, helpText)
		case len(args) == 2 && args[1] == "status":
			fmt.Fprintln(os.Stdout, statusHelp)
		case len(args) == 2 && args[1] == "on":
			fmt.Fprintln(os.Stdout, onHelp)
		case len(args) == 2 && args[1] == "off":
			fmt.Fprintln(os.Stdout, offHelp)
		default:
			fmt.Fprintln(os.Stderr, "Usage: ao help [on|off|status]")
			return 2
		}
		return 0
	case "on":
		return runOn(ctx, args[1:])
	case "off":
		return runOff(ctx, args[1:])
	case "status":
		return runStatus(ctx, args[1:])
	case "__helper":
		return report(session.Root(ctx, args[1:]))
	default:
		fmt.Fprintf(os.Stderr, "ao: unknown command %q. Run 'ao help' for available commands.\n", args[0])
		return 2
	}
}

func runOn(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("on", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	duration := session.DefaultDuration
	explicitDuration := false
	flags.Func("for", "Session length or forever", func(value string) error {
		var err error
		duration, err = session.ParseDuration(value)
		explicitDuration = true
		return err
	})
	allowBattery := flags.Bool("allow-battery", false, "Allow a session on battery")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stdout, onHelp)
			return 0
		}
		fmt.Fprintf(os.Stderr, "ao: %v\n%s\n", err, onUsage)
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, onUsage)
		return 2
	}
	if err := power.RequireMacBook(ctx); err != nil {
		return report(err)
	}
	if !explicitDuration && stdinIsTerminal(ctx) {
		var err error
		duration, err = promptDuration(ctx, os.Stdin, os.Stdout)
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stdout, "Cancelled.")
			return 0
		}
		if err != nil {
			return report(err)
		}
	}
	if err := ctx.Err(); err != nil {
		return report(err)
	}
	if err := session.Start(ctx, session.Options{Duration: duration, AllowBattery: *allowBattery}); err != nil {
		return report(err)
	}
	if duration == session.Forever {
		fmt.Fprintln(os.Stdout, "ON · Lid-closed session started with no time limit")
	} else {
		fmt.Fprintf(os.Stdout, "ON · Lid-closed session started for %s\n", duration)
	}
	return 0
}

func stdinIsTerminal(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "/bin/test", "-t", "0")
	cmd.Stdin = os.Stdin
	return cmd.Run() == nil
}

func runOff(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(os.Stdout, offHelp)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "Usage: ao off")
		return 2
	}
	if err := power.RequireMacBook(ctx); err != nil {
		return report(err)
	}
	return report(session.Stop(ctx))
}

func report(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "ao:", err)
		return 1
	}
	return 0
}

func runStatus(ctx context.Context, args []string) int {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	watch := flags.Bool("watch", false, "Refresh status until interrupted")
	asJSON := flags.Bool("json", false, "Print a single JSON snapshot")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stdout, statusHelp)
			return 0
		}
		fmt.Fprintf(os.Stderr, "ao: %v\n%s\n", err, statusUsage)
		return 2
	}
	if flags.NArg() != 0 || (*watch && *asJSON) {
		fmt.Fprintln(os.Stderr, statusUsage)
		return 2
	}
	if err := power.RequireMacBook(ctx); err != nil {
		return report(err)
	}
	if *watch {
		return watchStatus(ctx)
	}

	status := readStatus(ctx)
	var err error
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(status)
	} else {
		err = status.print(os.Stdout, "")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ao:", err)
	}
	if err != nil || len(status.Errors) != 0 {
		return 1
	}
	return 0
}

func watchStatus(ctx context.Context) int {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	separator := ""
	if info, err := os.Stdout.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" {
		separator = "\x1b[H\x1b[2J"
	}
	for ctx.Err() == nil {
		status := readStatus(ctx)
		if ctx.Err() != nil {
			return 0
		}
		if err := status.print(os.Stdout, separator); err != nil {
			fmt.Fprintln(os.Stderr, "ao:", err)
			return 1
		}
		if separator == "" {
			separator = "\n"
		}
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
		}
	}
	return 0
}

type status struct {
	State            string     `json:"status"`
	Session          string     `json:"session"`
	Forever          bool       `json:"forever,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	SecondsRemaining *int64     `json:"seconds_remaining,omitempty"`
	power.Snapshot
}

func readStatus(ctx context.Context) status {
	s := status{State: "off", Session: "off", Snapshot: power.Read(ctx)}
	record, err := session.Read()
	if err != nil {
		s.Errors = append(s.Errors, err.Error())
		s.Session = "unknown"
	} else if record != nil {
		s.Session = "active"
		s.Forever = record.Forever
		expired := false
		if !record.Forever {
			s.ExpiresAt = &record.ExpiresAt
			remaining := time.Until(record.ExpiresAt)
			seconds := int64(max(remaining, 0) / time.Second)
			s.SecondsRemaining = &seconds
			expired = remaining <= 0
		}
		s.State = "on"
		if !record.Active || expired {
			s.Session, s.State = "cleanup_pending", "check_required"
		} else if s.Override != power.OverrideEnabled {
			s.Errors = append(s.Errors, "macOS does not report the ao sleep override as enabled")
		}
		if !session.WatchdogLoaded(ctx) {
			s.Errors = append(s.Errors, "ao watchdog unavailable; run 'ao off' to restore sleep")
		}
	} else if s.Override == power.OverrideEnabled {
		s.State = "outside_ao"
	}
	if len(s.Errors) != 0 && s.State != "outside_ao" {
		s.State = "check_required"
	}
	return s
}

func (s status) print(w io.Writer, prefix string) error {
	headline := "OFF · No ao session"
	switch s.State {
	case "on":
		if s.Forever {
			headline = "ON · Forever (no time limit)"
		} else {
			headline = fmt.Sprintf("ON · %s left", time.Duration(*s.SecondsRemaining)*time.Second)
		}
	case "outside_ao":
		headline = "ON OUTSIDE AO · No ao session"
	case "check_required":
		headline = "CHECK REQUIRED"
		if s.Session == "cleanup_pending" {
			headline += " · Sleep restoration pending"
		}
	}
	override := "Unknown"
	switch s.Override {
	case power.OverrideEnabled:
		override = "Enabled system-wide"
	case power.OverrideDisabled:
		override = "Disabled"
	case power.OverrideNotReported:
		override = "Not reported by macOS"
	}
	supply := "Unknown"
	if s.Supply != nil {
		switch s.Supply.Source {
		case "ac":
			supply = "AC power"
		case "battery":
			supply = "Battery power"
		case "ups":
			supply = "UPS power"
		}
		if s.Supply.BatteryPercent != nil {
			supply += fmt.Sprintf(" · %d%% battery", *s.Supply.BatteryPercent)
		}
	}
	idle := "Unknown"
	if s.IdleSleep != nil {
		idle = "Allowed"
		if s.IdleSleep.Prevented {
			idle = "Prevented (owner not reported)"
			if len(s.IdleSleep.Owners) > 0 {
				idle = "Prevented by " + strings.Join(s.IdleSleep.Owners, ", ")
			}
		}
	}
	var output strings.Builder
	fmt.Fprintf(&output, "%s%s\n  Power           %s\n  Sleep override  %s\n  Idle assertion  %s\n", prefix, headline, supply, override, idle)
	for _, message := range s.Errors {
		fmt.Fprintf(&output, "  Error           %s\n", message)
	}
	_, err := io.WriteString(w, output.String())
	return err
}
