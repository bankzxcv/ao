package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/bankzxcv/ao/internal/session"
)

const durationMenu = `Keep the Mac awake for

  1) 1 hour (default)
  2) 4 hours
  3) 8 hours
  4) 12 hours
  5) 24 hours
  6) Forever
  7) Custom hours
  q) Cancel
`

func promptDuration(ctx context.Context, in io.Reader, out io.Writer) (time.Duration, error) {
	// Terminal reads can block until Enter, even after Ctrl+C cancels the CLI context.
	type result struct {
		duration time.Duration
		err      error
	}
	selected := make(chan result, 1)
	go func() {
		duration, err := selectDuration(in, out)
		selected <- result{duration, err}
	}()
	select {
	case choice := <-selected:
		return choice.duration, choice.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func selectDuration(in io.Reader, out io.Writer) (time.Duration, error) {
	durations := []time.Duration{session.DefaultDuration, 4 * time.Hour, 8 * time.Hour, 12 * time.Hour, 24 * time.Hour, session.Forever}
	input := bufio.NewScanner(in)
	fmt.Fprint(out, durationMenu, "\n")
	custom := false
	for {
		if custom {
			fmt.Fprint(out, "Hours (e.g. 2.5, or q to cancel): ")
		} else {
			fmt.Fprint(out, "Choose [1]: ")
		}
		if !input.Scan() {
			if err := input.Err(); err != nil {
				return 0, err
			}
			return 0, context.Canceled
		}
		choice := strings.TrimSpace(input.Text())
		if strings.EqualFold(choice, "q") {
			return 0, context.Canceled
		}
		if custom {
			hours, err := strconv.ParseFloat(choice, 64)
			if err == nil && hours > 0 {
				if duration, err := session.ParseDuration(choice + "h"); err == nil {
					return duration, nil
				}
			}
			fmt.Fprintln(out, "Enter a positive number of hours, such as 2.5.")
			continue
		}
		switch choice {
		case "":
			return session.DefaultDuration, nil
		case "7":
			custom = true
		default:
			if index, err := strconv.Atoi(choice); err == nil && index >= 1 && index <= len(durations) {
				return durations[index-1], nil
			}
			fmt.Fprintln(out, "Choose 1 through 7, or q to cancel.")
		}
	}
}
