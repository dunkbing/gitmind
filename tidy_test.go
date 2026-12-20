package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dunkbing/gitmind/internal/gitsync"
)

func TestTidy(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "notes")
	if err := gitsync.Init(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string) {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("general/prefs.md", "---\ntitle: Prefs\n---\n\n- [preference] use bun\n")
	put("general/prefs-previous.md", "---\ntitle: Prefs\ntags: [old]\n---\n\n- [preference] use bun\n- [preference] one-line commits\n")
	put("myapp/stack.md", "- [preference] use bun\n- [setup] node 22\n")

	if _, err := (&gitsync.Repo{Dir: dir}).Commit(ctx, "seed"); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := tidyCmd(ctx, dir, []string{"--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var found []finding
	if err := json.Unmarshal(out.Bytes(), &found); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	kinds := map[string]int{}
	for _, f := range found {
		kinds[f.Kind]++
	}
	if kinds["previous"] != 1 || kinds["duplicate-fact"] != 1 {
		t.Fatalf("findings = %+v", found)
	}

	out.Reset()
	if err := tidyCmd(ctx, dir, []string{"--fix"}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "general", "prefs-previous.md")); err == nil {
		t.Error("the -previous note is still there")
	}
	merged, _ := os.ReadFile(filepath.Join(dir, "general", "prefs.md"))
	if !strings.Contains(string(merged), "one-line commits") || !strings.Contains(string(merged), "old") || strings.Count(string(merged), "use bun") != 1 {
		t.Errorf("merged note:\n%s", merged)
	}
	if !strings.Contains(out.String(), "merged into") || strings.Contains(out.String(), "previous:") {
		t.Errorf("output:\n%s", out.String())
	}
}
