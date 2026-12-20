package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dunkbing/gitmind/internal/memory"
	"github.com/dunkbing/gitmind/internal/notes"
)

// finding is something worth cleaning up. Fix is how: a command, or what an
// agent should do with notes (read both, merge with edit, delete one).
type finding struct {
	Kind   string   `json:"kind"`
	Notes  []string `json:"notes"`
	Detail string   `json:"detail"`
	Fix    string   `json:"fix"`
}

// tidyCmd finds leftovers and repetition in the notes: "-previous.md" copies
// that setup or an old merge left beside a note, and facts written in more
// than one note. --fix merges the leftovers into their notes; duplicate facts
// are for an agent to settle, since which note should keep one is a judgment.
func tidyCmd(ctx context.Context, dir string, args []string, out io.Writer) error {
	f := flag.NewFlagSet("tidy", flag.ContinueOnError)
	asJSON := f.Bool("json", false, "print the findings as JSON, for agents")
	fix := f.Bool("fix", false, `merge each "-previous.md" note into its note`)
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	found, err := tidyFindings(dir)
	if err != nil {
		return err
	}
	if *fix {
		app, err := memory.Open(dir, log.New(io.Discard, "", 0))
		if err != nil {
			return err
		}
		defer app.Close()
		var rest []finding
		for _, fd := range found {
			if fd.Kind != "previous" {
				rest = append(rest, fd)
				continue
			}
			changed, err := app.Absorb(ctx, fd.Notes[0], fd.Notes[1])
			if err != nil {
				fmt.Fprintf(os.Stderr, "couldn't merge %s: %v\n", fd.Notes[1], err)
				rest = append(rest, fd)
				continue
			}
			what := "was already in"
			if changed {
				what = "merged into"
			}
			fmt.Fprintf(out, "✓ %s %s %s and removed\n", fd.Notes[1], what, fd.Notes[0])
		}
		found = rest
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(found)
	}
	for _, fd := range found {
		fmt.Fprintf(out, "! %s: %s\n    notes: %s\n    fix: %s\n", fd.Kind, fd.Detail, strings.Join(fd.Notes, ", "), fd.Fix)
	}
	if len(found) == 0 {
		fmt.Fprintln(out, "✓ nothing to tidy")
	}
	return nil
}

func tidyFindings(dir string) ([]finding, error) {
	paths := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case p != dir && strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return filepath.SkipDir
			}
		case !d.IsDir() && strings.HasSuffix(d.Name(), ".md"):
			rel, _ := filepath.Rel(dir, p)
			paths[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rels := make([]string, 0, len(paths))
	for p := range paths {
		rels = append(rels, p)
	}
	sort.Strings(rels)

	var found []finding
	facts := map[string][]string{} // normalized fact -> notes that have it
	for _, rel := range rels {
		if base := strings.TrimSuffix(rel, "-previous.md") + ".md"; strings.HasSuffix(rel, "-previous.md") && paths[base] {
			found = append(found, finding{"previous", []string{base, rel}, "an older copy was left beside the note", "gitmind tidy --fix"})
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, l := range strings.Split(notes.Parse(rel, data).Body, "\n") {
			if l = strings.ToLower(strings.TrimSpace(l)); strings.HasPrefix(l, "- [") && !seen[l] {
				seen[l] = true
				facts[l] = append(facts[l], rel)
			}
		}
	}
	var dups []string
	for fact, in := range facts {
		if len(in) > 1 {
			dups = append(dups, fact)
		}
	}
	sort.Strings(dups)
	for _, fact := range dups[:min(len(dups), 20)] {
		found = append(found, finding{"duplicate-fact", facts[fact], fact, "keep the fact in one note (gitmind edit --operation supersede or find_replace in the other) and link with [[Title]]"})
	}
	if len(dups) > 20 {
		found = append(found, finding{"duplicate-fact", nil, fmt.Sprintf("%d more duplicate facts not listed", len(dups)-20), "run gitmind tidy again after fixing these"})
	}
	return found, nil
}
