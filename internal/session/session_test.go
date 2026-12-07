package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bankzxcv/ao/internal/power"
)

type fakeMachine struct {
	clock       time.Time
	supply      *power.Supply
	override    power.Override
	writeFailed bool
}

func testSession(t *testing.T) (controller, *fakeMachine) {
	t.Helper()
	mac := &fakeMachine{
		clock:    time.Now(),
		supply:   &power.Supply{Source: "ac"},
		override: power.OverrideNotReported,
	}
	c := controller{
		dir: t.TempDir(),
		now: func() time.Time { return mac.clock },
		readOverride: func(context.Context) (power.Override, error) {
			return mac.override, nil
		},
		readSupply: func(context.Context) (*power.Supply, error) {
			return mac.supply, nil
		},
		setOverride: func(_ context.Context, enabled bool) error {
			if mac.writeFailed {
				return errors.New("pmset failed")
			}
			mac.override = power.OverrideDisabled
			if enabled {
				mac.override = power.OverrideEnabled
			}
			return nil
		},
	}
	return c, mac
}

func TestStartAndWatchdog(t *testing.T) {
	for _, reason := range []string{"expired", "rebooted", "unplugged", "low battery"} {
		t.Run(reason, func(t *testing.T) {
			c, mac := testSession(t)
			ctx := context.Background()
			bootID := "first-boot"
			if err := c.start(ctx, Options{Duration: time.Hour, AllowBattery: reason == "low battery"}, bootID); err != nil {
				t.Fatal(err)
			}
			if err := c.sweep(ctx, bootID); err != nil {
				t.Fatal(err)
			}
			if record, err := c.read(); err != nil || record == nil || !record.Active || mac.override != power.OverrideEnabled {
				t.Fatalf("expected an active session, got %+v, %s, %v", record, mac.override, err)
			}
			switch reason {
			case "expired":
				mac.clock = mac.clock.Add(time.Hour)
			case "rebooted":
				bootID = "second-boot"
			case "unplugged":
				mac.supply.Source = "battery"
			case "low battery":
				charge := BatteryFloor
				mac.supply = &power.Supply{Source: "battery", BatteryPercent: &charge}
			}
			if err := c.sweep(ctx, bootID); err != nil {
				t.Fatal(err)
			}
			if record, err := c.read(); err != nil || record != nil || mac.override != power.OverrideDisabled {
				t.Fatalf("expected sleep restored, got %+v, %s, %v", record, mac.override, err)
			}
		})
	}
}

func TestWatchdogRetriesFailedStop(t *testing.T) {
	c, mac := testSession(t)
	ctx := context.Background()
	if err := c.start(ctx, Options{Duration: time.Hour}, "boot"); err != nil {
		t.Fatal(err)
	}
	record, err := c.read()
	if err != nil || record == nil {
		t.Fatalf("expected a session record, got %+v, %v", record, err)
	}
	mac.writeFailed = true
	if err := c.clear(ctx, *record); err == nil {
		t.Fatal("expected stop to fail")
	}
	mac.writeFailed = false
	if err := c.sweep(ctx, "boot"); err != nil {
		t.Fatal(err)
	}
	if record, err := c.read(); err != nil || record != nil || mac.override != power.OverrideDisabled {
		t.Fatalf("expected sleep restored by retry, got %+v, %s, %v", record, mac.override, err)
	}
}

func TestDoesNotClaimExternalOverride(t *testing.T) {
	c, mac := testSession(t)
	ctx := context.Background()
	mac.override = power.OverrideEnabled
	if err := c.start(ctx, Options{Duration: time.Hour}, "boot"); err == nil {
		t.Fatal("expected start to refuse an external override")
	}
	if err := c.sweep(ctx, "boot"); err != nil {
		t.Fatal(err)
	}
	if record, err := c.read(); err != nil || record != nil || mac.override != power.OverrideEnabled {
		t.Fatalf("expected external override untouched, got %+v, %s, %v", record, mac.override, err)
	}
}

func TestWatchdogRecoversInterruptedStart(t *testing.T) {
	c, mac := testSession(t)
	record := Record{BootID: "boot", ExpiresAt: mac.clock.Add(time.Hour), Previous: mac.override}
	if err := c.save(record); err != nil {
		t.Fatal(err)
	}
	mac.override = power.OverrideEnabled
	if err := c.sweep(context.Background(), "boot"); err != nil {
		t.Fatal(err)
	}
	if record, err := c.read(); err != nil || record != nil || mac.override != power.OverrideDisabled {
		t.Fatalf("expected an interrupted start to be cleaned up, got %+v, %s, %v", record, mac.override, err)
	}
}

func TestForeverHasNoDeadline(t *testing.T) {
	c, mac := testSession(t)
	ctx := context.Background()
	if err := c.start(ctx, Options{Duration: Forever}, "boot"); err != nil {
		t.Fatal(err)
	}
	mac.clock = mac.clock.Add(36 * time.Hour)
	if err := c.sweep(ctx, "boot"); err != nil {
		t.Fatal(err)
	}
	record, err := c.read()
	if err != nil || record == nil || !record.Forever || mac.override != power.OverrideEnabled {
		t.Fatalf("expected forever session to remain on, got %+v, %s, %v", record, mac.override, err)
	}
	if err := c.sweep(ctx, "new-boot"); err != nil {
		t.Fatal(err)
	}
	if record, err := c.read(); err != nil || record != nil || mac.override != power.OverrideDisabled {
		t.Fatalf("expected reboot to end forever session, got %+v, %s, %v", record, mac.override, err)
	}
}
