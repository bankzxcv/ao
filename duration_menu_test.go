package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bankzxcv/ao/internal/session"
)

func TestDurationMenu(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  time.Duration
	}{
		{"default", "\n", time.Hour},
		{"one hour", "1\n", time.Hour},
		{"four hours", "2\n", 4 * time.Hour},
		{"eight hours", "3\n", 8 * time.Hour},
		{"twelve hours", "4\n", 12 * time.Hour},
		{"day", "5\n", 24 * time.Hour},
		{"forever", "6\n", session.Forever},
		{"custom", "7\n2.5\n", 150 * time.Minute},
		{"retry invalid number", "8\n7\n0\n3\n", 3 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := selectDuration(strings.NewReader(tt.input), io.Discard)
			if err != nil || got != tt.want {
				t.Fatalf("selected %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestCancelDurationMenu(t *testing.T) {
	for _, input := range []string{"", "q\n", "7\nq\n"} {
		if _, err := selectDuration(strings.NewReader(input), io.Discard); !errors.Is(err, context.Canceled) {
			t.Fatalf("input %q: expected cancellation, got %v", input, err)
		}
	}
}
