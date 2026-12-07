package power

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Override string

const (
	OverrideEnabled     Override = "enabled"
	OverrideDisabled    Override = "disabled"
	OverrideNotReported Override = "not_reported"
	OverrideUnknown     Override = "unknown"
)

type Supply struct {
	Source         string `json:"source"`
	BatteryPercent *int   `json:"battery_percent"`
}

type IdleSleep struct {
	Prevented bool     `json:"prevented"`
	Owners    []string `json:"owners"`
}

type Snapshot struct {
	Override  Override   `json:"macos_sleep_override"`
	Supply    *Supply    `json:"power"`
	IdleSleep *IdleSleep `json:"idle_sleep"`
	Errors    []string   `json:"errors,omitempty"`
}

func Read(ctx context.Context) Snapshot {
	override, overrideErr := ReadOverride(ctx)
	supply, supplyErr := ReadSupply(ctx)
	idle, idleErr := query(ctx, parseIdleSleep, "assertions")
	snapshot := Snapshot{Override: override, Supply: supply, IdleSleep: idle}
	if overrideErr != nil {
		snapshot.Override = OverrideUnknown
	}
	for _, err := range []error{overrideErr, supplyErr, idleErr} {
		if err != nil {
			snapshot.Errors = append(snapshot.Errors, err.Error())
		}
	}
	return snapshot
}

func ReadOverride(ctx context.Context) (Override, error) {
	return query(ctx, parseOverride)
}

func ReadSupply(ctx context.Context) (*Supply, error) {
	return query(ctx, parseSupply, "batt")
}

func SetOverride(ctx context.Context, enabled bool) error {
	value := "0"
	if enabled {
		value = "1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-a", "disablesleep", value).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pmset disablesleep %s: %w %s", value, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func query[T any](ctx context.Context, parse func(string) (T, error), options ...string) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	args := append([]string{"-g"}, options...)
	output, err := exec.CommandContext(ctx, "/usr/bin/pmset", args...).Output()
	if err != nil {
		var zero T
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return zero, fmt.Errorf("pmset %s: %w", strings.Join(args, " "), err)
	}
	value, err := parse(string(output))
	if err != nil {
		return value, fmt.Errorf("pmset %s: %w", strings.Join(args, " "), err)
	}
	return value, nil
}

func parseOverride(output string) (Override, error) {
	foundSection := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch line {
		case "System-wide power settings:":
			foundSection = true
		case "Currently in use:":
			if foundSection {
				return OverrideNotReported, nil
			}
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "SleepDisabled" {
			continue
		}
		if len(fields) == 2 {
			switch fields[1] {
			case "1":
				return OverrideEnabled, nil
			case "0":
				return OverrideDisabled, nil
			}
		}
		return OverrideUnknown, fmt.Errorf("invalid SleepDisabled value")
	}
	return OverrideUnknown, fmt.Errorf("unrecognized system power settings")
}

var (
	powerSource = regexp.MustCompile(`(?m)^Now drawing from '([^']+)'`)
	battery     = regexp.MustCompile(`(?m)^[ \t]*-InternalBattery[^\r\n]*?[ \t]([0-9]{1,3})%;`)
	idleFlag    = regexp.MustCompile(`(?m)^[ \t]*PreventUserIdleSystemSleep[ \t]+([01])[ \t]*\r?$`)
	idleOwner   = regexp.MustCompile(`(?m)^[ \t]*pid [0-9]+\(([^\r\n]+)\):[ \t]+\[[^\r\n\]]+\][ \t]+\S+[ \t]+PreventUserIdleSystemSleep[ \t]+named:`)
)

func parseSupply(output string) (*Supply, error) {
	match := powerSource.FindStringSubmatch(output)
	if match == nil {
		return nil, fmt.Errorf("power source was not reported")
	}
	supply := &Supply{}
	switch match[1] {
	case "AC Power":
		supply.Source = "ac"
	case "Battery Power":
		supply.Source = "battery"
	case "UPS Power":
		supply.Source = "ups"
	default:
		return nil, fmt.Errorf("unrecognized power source %q", match[1])
	}
	if match := battery.FindStringSubmatch(output); match != nil {
		percent, _ := strconv.Atoi(match[1])
		if percent > 100 {
			return supply, fmt.Errorf("invalid battery percentage %d", percent)
		}
		supply.BatteryPercent = &percent
	}
	return supply, nil
}

func parseIdleSleep(output string) (*IdleSleep, error) {
	match := idleFlag.FindStringSubmatch(output)
	if match == nil {
		return nil, fmt.Errorf("idle sleep assertion status was not reported")
	}
	idle := &IdleSleep{Prevented: match[1] == "1", Owners: []string{}}
	if idle.Prevented {
		for _, match := range idleOwner.FindAllStringSubmatch(output, -1) {
			idle.Owners = append(idle.Owners, match[1])
		}
		slices.Sort(idle.Owners)
		idle.Owners = slices.Compact(idle.Owners)
	}
	return idle, nil
}
