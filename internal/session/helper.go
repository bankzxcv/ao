package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bankzxcv/ao/internal/power"
)

const (
	label         = "local.ao.sleep-override"
	helperPath    = "/Library/PrivilegedHelperTools/" + label
	plistPath     = "/Library/LaunchDaemons/" + label + ".plist"
	launchctl     = "/bin/launchctl"
	service       = "system/" + label
	helperVersion = 2
)

const watchdogPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + label + `</string>
  <key>ProgramArguments</key>
  <array><string>` + helperPath + `</string><string>__helper</string><string>sweep</string></array>
  <key>RunAtLoad</key><true/>
  <key>StartInterval</key><integer>10</integer>
</dict>
</plist>
`

func Start(ctx context.Context, opts Options) error {
	supply, err := power.ReadSupply(ctx)
	if err != nil {
		return err
	}
	if err := checkSupply(supply, opts.AllowBattery); err != nil {
		return err
	}
	if record, err := Read(); err != nil {
		return err
	} else if record == nil {
		value, err := power.ReadOverride(ctx)
		if err != nil {
			return err
		}
		if value == power.OverrideEnabled {
			return errors.New("the system-wide sleep override is already enabled outside ao")
		}
	}
	if err := ensureHelper(ctx); err != nil {
		return err
	}
	duration := opts.Duration.String()
	if opts.Duration == Forever {
		duration = "forever"
	}
	return sudo(ctx, helperPath, "__helper", "start", duration, strconv.FormatBool(opts.AllowBattery))
}

func ensureHelper(ctx context.Context) error {
	err := checkRootPath(helperPath, false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		output, err := outputWithTimeout(ctx, helperPath, "__helper", "version")
		if err == nil {
			installed, err := strconv.Atoi(strings.TrimSpace(string(output)))
			if err == nil && installed >= helperVersion {
				return nil
			}
		}
	}
	source, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "ao needs administrator approval to install or update its sleep-restore helper.")
	if err := sudo(ctx, "/usr/bin/install", "-S", "-o", "root", "-g", "wheel", "-m", "0755", source, helperPath); err != nil {
		return fmt.Errorf("install ao helper: %w", err)
	}
	return checkRootPath(helperPath, false)
}

func Stop(ctx context.Context) error {
	record, err := Read()
	if err != nil {
		return err
	}
	if record == nil {
		fmt.Println("No ao session is active.")
		return nil
	}
	if err := checkRootPath(helperPath, false); err != nil {
		return fmt.Errorf("cannot run the ao helper: %w", err)
	}
	return sudo(ctx, helperPath, "__helper", "stop")
}

func sudo(ctx context.Context, program string, args ...string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", append([]string{program}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func Root(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "version" {
		fmt.Println(helperVersion)
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("the ao helper requires administrator privileges")
	}
	if len(args) == 0 {
		return errors.New("missing ao helper action")
	}
	if err := os.Mkdir(stateDir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := checkRootPath(stateDir, true); err != nil {
		return err
	}
	if err := os.Chmod(stateDir, 0755); err != nil {
		return err
	}
	c := controller{
		dir:          stateDir,
		now:          time.Now,
		readOverride: power.ReadOverride,
		readSupply:   power.ReadSupply,
		setOverride:  power.SetOverride,
	}
	lock, err := c.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	switch args[0] {
	case "start":
		if len(args) != 3 {
			return errors.New("invalid ao helper start arguments")
		}
		if err := power.RequireMacBook(ctx); err != nil {
			return err
		}
		duration, err := ParseDuration(args[1])
		if err != nil {
			return err
		}
		allowBattery, err := strconv.ParseBool(args[2])
		if err != nil {
			return err
		}
		bootID, err := getBootID(ctx)
		if err != nil {
			return err
		}
		if err := ensureWatchdog(ctx); err != nil {
			return err
		}
		if err := c.sweep(ctx, bootID); err != nil {
			return err
		}
		return c.start(ctx, Options{Duration: duration, AllowBattery: allowBattery}, bootID)
	case "stop":
		record, err := c.read()
		if err != nil || record == nil {
			return err
		}
		if err := c.clear(ctx, *record); err != nil {
			return err
		}
		fmt.Println("OFF · ao session ended")
		return nil
	case "sweep":
		// Expire a managed session if the boot ID cannot be read.
		bootID, _ := getBootID(ctx)
		return c.sweep(ctx, bootID)
	default:
		return errors.New("unknown ao helper action")
	}
}

func getBootID(ctx context.Context) (string, error) {
	output, err := outputWithTimeout(ctx, "/usr/sbin/sysctl", "-n", "kern.bootsessionuuid")
	if err != nil {
		return "", err
	}
	bootID := strings.TrimSpace(string(output))
	if bootID == "" {
		return "", errors.New("macOS did not report a boot session ID")
	}
	return bootID, nil
}

func WatchdogLoaded(ctx context.Context) bool {
	_, err := outputWithTimeout(ctx, launchctl, "print", service)
	return err == nil
}

func ensureWatchdog(ctx context.Context) error {
	if err := checkRootPath(helperPath, false); err != nil {
		return err
	}
	if err := checkRootPath(plistPath, false); errors.Is(err, os.ErrNotExist) {
		if err := writeAtomic(plistPath, []byte(watchdogPlist)); err != nil {
			return fmt.Errorf("install ao LaunchDaemon: %w", err)
		}
	} else if err != nil {
		return err
	}
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, []byte(watchdogPlist)) {
		return fmt.Errorf("unexpected ao LaunchDaemon configuration at %s", plistPath)
	}
	if !WatchdogLoaded(ctx) {
		if _, err := outputWithTimeout(ctx, launchctl, "bootstrap", "system", plistPath); err != nil {
			return fmt.Errorf("load ao watchdog: %w", err)
		}
		if !WatchdogLoaded(ctx) {
			return errors.New("macOS did not confirm that the ao watchdog loaded")
		}
	}
	return nil
}

func outputWithTimeout(ctx context.Context, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s: %w %s", path, err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

func checkRootPath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	mode := info.Mode()
	if info.Sys().(*syscall.Stat_t).Uid != 0 || mode.Perm()&0022 != 0 ||
		(directory && !mode.IsDir()) || (!directory && !mode.IsRegular()) {
		return fmt.Errorf("ao requires a root-owned, non-writable-by-others path at %s", path)
	}
	return nil
}
