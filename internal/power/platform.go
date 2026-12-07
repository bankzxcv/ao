package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func RequireMacBook(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return errors.New("ao requires a MacBook running macOS")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/sbin/system_profiler", "SPHardwareDataType", "-json").Output()
	if err != nil {
		return fmt.Errorf("identify this Mac: %w", err)
	}
	name, err := macModelName(output)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(name, "MacBook") {
		return fmt.Errorf("ao requires a MacBook running macOS (detected %s)", name)
	}
	return nil
}

func macModelName(output []byte) (string, error) {
	var profile struct {
		Hardware []struct {
			Name string `json:"machine_name"`
		} `json:"SPHardwareDataType"`
	}
	if err := json.Unmarshal(output, &profile); err != nil {
		return "", fmt.Errorf("read the Mac hardware profile: %w", err)
	}
	if len(profile.Hardware) == 0 || strings.TrimSpace(profile.Hardware[0].Name) == "" {
		return "", errors.New("macOS did not report a Mac model name")
	}
	return strings.TrimSpace(profile.Hardware[0].Name), nil
}
