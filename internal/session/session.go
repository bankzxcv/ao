package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/bankzxcv/ao/internal/power"
)

const (
	DefaultDuration = time.Hour
	Forever         = time.Duration(0)
	BatteryFloor    = 15
	stateDir        = "/var/db/local.ao.sleep-override"
)

type Options struct {
	Duration     time.Duration
	AllowBattery bool
}

type Record struct {
	BootID       string         `json:"boot_id"`
	ExpiresAt    time.Time      `json:"expires_at"`
	Forever      bool           `json:"forever,omitempty"`
	AllowBattery bool           `json:"allow_battery"`
	Previous     power.Override `json:"previous_override"`
	Active       bool           `json:"active"`
}

func ParseDuration(value string) (time.Duration, error) {
	if value == "forever" {
		return Forever, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, errors.New("use a positive duration such as 4h, or forever")
	}
	return duration, nil
}

type controller struct {
	dir          string
	now          func() time.Time
	readOverride func(context.Context) (power.Override, error)
	readSupply   func(context.Context) (*power.Supply, error)
	setOverride  func(context.Context, bool) error
}

func (c controller) start(ctx context.Context, opts Options, bootID string) error {
	if opts.Duration < 0 {
		return errors.New("duration cannot be negative")
	}
	if record, err := c.read(); err != nil {
		return err
	} else if record != nil {
		return errors.New("an ao session already exists; run 'ao off' before starting another")
	}
	supply, err := c.readSupply(ctx)
	if err != nil {
		return err
	}
	if err := checkSupply(supply, opts.AllowBattery); err != nil {
		return err
	}
	previous, err := c.readOverride(ctx)
	if err != nil {
		return err
	}
	switch previous {
	case power.OverrideEnabled:
		return errors.New("the system-wide sleep override is already enabled outside ao")
	case power.OverrideDisabled, power.OverrideNotReported:
	default:
		return errors.New("cannot determine the system-wide sleep override")
	}

	record := Record{
		BootID:       bootID,
		Forever:      opts.Duration == Forever,
		AllowBattery: opts.AllowBattery,
		Previous:     previous,
	}
	if !record.Forever {
		record.ExpiresAt = c.now().Add(opts.Duration)
	}
	// A pending record gives the watchdog enough information to recover an interrupted start.
	if err := c.save(record); err != nil {
		return err
	}
	if err := c.setAndVerify(ctx, true); err != nil {
		return c.rollback(record, err)
	}
	record.Active = true
	if err := c.save(record); err != nil {
		return c.rollback(record, err)
	}
	return nil
}

func (c controller) rollback(record Record, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := c.clear(ctx, record); err != nil {
		return errors.Join(cause, fmt.Errorf("cleanup pending: %w", err))
	}
	return cause
}

func (c controller) clear(ctx context.Context, record Record) error {
	var journalErr error
	if record.Active {
		record.Active = false
		journalErr = c.save(record)
	}
	value, err := c.readOverride(ctx)
	if err != nil || !overrideCleared(value) {
		if err := c.setAndVerify(ctx, false); err != nil {
			return errors.Join(err, journalErr)
		}
	}
	if err := os.Remove(c.recordPath()); err != nil {
		return fmt.Errorf("remove completed session record: %w", err)
	}
	return syncDir(c.dir)
}

func (c controller) sweep(ctx context.Context, bootID string) error {
	record, err := c.read()
	if err != nil || record == nil {
		return err
	}
	if record.Active && record.BootID == bootID && (record.Forever || c.now().Before(record.ExpiresAt)) {
		supply, err := c.readSupply(ctx)
		if err == nil && checkSupply(supply, record.AllowBattery) == nil {
			return nil
		}
	}
	return c.clear(ctx, *record)
}

func (c controller) setAndVerify(ctx context.Context, enabled bool) error {
	if err := c.setOverride(ctx, enabled); err != nil {
		return err
	}
	value, err := c.readOverride(ctx)
	if err != nil {
		return err
	}
	if (enabled && value != power.OverrideEnabled) || (!enabled && !overrideCleared(value)) {
		return fmt.Errorf("macOS did not confirm the sleep override change (reported %s)", value)
	}
	return nil
}

func overrideCleared(value power.Override) bool {
	return value == power.OverrideDisabled || value == power.OverrideNotReported
}

func checkSupply(supply *power.Supply, allowBattery bool) error {
	if supply != nil && supply.Source == "ac" {
		return nil
	}
	if supply == nil || supply.Source != "battery" {
		return errors.New("ao requires AC power or a supported internal battery")
	}
	if !allowBattery {
		return errors.New("connect AC power or add --allow-battery")
	}
	if supply.BatteryPercent == nil || *supply.BatteryPercent <= BatteryFloor {
		return fmt.Errorf("battery charge must be above %d%%", BatteryFloor)
	}
	return nil
}

func Read() (*Record, error) {
	return (controller{dir: stateDir}).read()
}

func (c controller) recordPath() string {
	return filepath.Join(c.dir, "session.json")
}

func (c controller) read() (*Record, error) {
	data, err := os.ReadFile(c.recordPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ao session: %w", err)
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("read ao session: %w", err)
	}
	if record.BootID == "" || record.ExpiresAt.IsZero() != record.Forever || !overrideCleared(record.Previous) {
		return nil, errors.New("invalid ao session record")
	}
	return &record, nil
}

func (c controller) save(record Record) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return writeAtomic(c.recordPath(), data)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".ao-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0644); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (c controller) lock() (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(c.dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
