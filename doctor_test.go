package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dunkbing/gitmind/internal/gitsync"
)

func TestParseEtime(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"00:05":       5 * time.Second,
		"12:34":       12*time.Minute + 34*time.Second,
		"01:02:03":    time.Hour + 2*time.Minute + 3*time.Second,
		"3-04:00:00":  3*24*time.Hour + 4*time.Hour,
		"12-06:32:13": 12*24*time.Hour + 6*time.Hour + 32*time.Minute + 13*time.Second,
	} {
		if got := parseEtime(in); got != want {
			t.Errorf("parseEtime(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestDoctor(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "notes")
	var out bytes.Buffer

	// Not a notes repository: a failure, exit status 1.
	if err := doctorCmd(ctx, dir, nil, &out); !errors.Is(err, errChecksFailed) || !strings.Contains(out.String(), "gitmind setup") {
		t.Fatalf("missing folder: err=%v out=%s", err, out.String())
	}

	// A local-only repository is healthy, but says the notes aren't shared.
	if err := gitsync.Init(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := doctorCmd(ctx, dir, []string{"--json"}, &out); err != nil {
		t.Fatalf("local repo: %v\n%s", err, out.String())
	}
	var checks []check
	if err := json.Unmarshal(out.Bytes(), &checks); err != nil {
		t.Fatalf("--json isn't JSON: %v\n%s", err, out.String())
	}
	got := map[string]check{}
	for _, c := range checks {
		got[c.Name] = c
	}
	if got["notes"].Status != "ok" || got["index"].Status != "ok" || got["remote"].Status != "warn" || got["remote"].Fix == "" {
		t.Errorf("checks = %+v", got)
	}
}
