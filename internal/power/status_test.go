package power

import (
	"slices"
	"testing"
)

func TestParseOverride(t *testing.T) {
	const header = "System-wide power settings:\n"
	const profile = "Currently in use:\n sleep 10 (sleep prevented by powerd, Amphetamine)\n"
	tests := []struct {
		name   string
		output string
		want   Override
	}{
		{"enabled", header + " SleepDisabled\t\t1\n" + profile, OverrideEnabled},
		{"disabled", header + " SleepDisabled\t\t0\n" + profile, OverrideDisabled},
		{"omitted with idle blocker", header + profile, OverrideNotReported},
		{"invalid value", header + " SleepDisabled 2\n" + profile, OverrideUnknown},
		{"unrecognized output", "", OverrideUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOverride(tt.output)
			if got != tt.want || (err != nil) != (tt.want == OverrideUnknown) {
				t.Fatalf("got %q with error %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestParseIdleSleep(t *testing.T) {
	const output = `Assertion status system-wide:
   PreventUserIdleDisplaySleep    1
   PreventSystemSleep             0
   PreventUserIdleSystemSleep     1
Listed by owning process:
   pid 599(powerd): [0x1] 00:22:02 PreventUserIdleSystemSleep named: "Powerd"
   pid 599(powerd): [0x2] 00:01:00 PreventUserIdleSystemSleep named: "Another assertion"
   pid 4361(Amphetamine): [0x3] 213:14:54 PreventUserIdleSystemSleep named: "Amphetamine"
   pid 501(Display Tool): [0x4] 00:04:00 PreventUserIdleDisplaySleep named: "Display Tool"
`
	idle, err := parseIdleSleep(output)
	if err != nil || !idle.Prevented || !slices.Equal(idle.Owners, []string{"Amphetamine", "powerd"}) {
		t.Fatalf("got %+v with error %v, want an idle assertion from Amphetamine and powerd", idle, err)
	}
}

func TestParseSupply(t *testing.T) {
	const output = "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=39256163)\t87%; discharging; present: true\n"
	supply, err := parseSupply(output)
	if err != nil || supply.Source != "battery" || supply.BatteryPercent == nil || *supply.BatteryPercent != 87 {
		t.Fatalf("got %+v with error %v, want battery power at 87%%", supply, err)
	}
	supply, err = parseSupply("Now drawing from 'AC Power'\n")
	if err != nil || supply.Source != "ac" || supply.BatteryPercent != nil {
		t.Fatalf("got %+v with error %v, want AC power with no battery reading", supply, err)
	}
}
