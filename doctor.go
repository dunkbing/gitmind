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
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dunkbing/gitmind/internal/gitsync"
	"github.com/dunkbing/gitmind/internal/lockfile"
	"github.com/dunkbing/gitmind/internal/memory"
	"github.com/dunkbing/gitmind/internal/update"
)

// errChecksFailed makes the process exit 1 after doctor has printed.
var errChecksFailed = errors.New("some checks failed")

// check is one finding. Fix is a command (or a short instruction) that
// resolves it, so an agent can act on the --json output.
type check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn or fail
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// doctorCmd diagnoses the notes folder, sync, locks, stale processes and agent
// setup. Exit status 1 means a check failed.
func doctorCmd(ctx context.Context, dir string, args []string, out io.Writer) error {
	f := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := f.Bool("json", false, "print the checks as JSON, for agents")
	fix := f.Bool("fix", false, "retry the sync when notes are waiting to be pushed")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	checks := runDoctor(ctx, dir, *fix)
	failed := false
	for _, c := range checks {
		failed = failed || c.Status == "fail"
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.Encode(checks)
	} else {
		mark := map[string]string{"ok": "✓", "warn": "!", "fail": "✗"}
		for _, c := range checks {
			fmt.Fprintf(out, "%s %s: %s\n", mark[c.Status], c.Name, c.Detail)
			if c.Fix != "" && c.Status != "ok" {
				fmt.Fprintf(out, "    fix: %s\n", c.Fix)
			}
		}
	}
	if failed {
		return errChecksFailed
	}
	return nil
}

func runDoctor(ctx context.Context, dir string, fix bool) []check {
	var cs []check
	add := func(name, status, detail, fixHint string) {
		cs = append(cs, check{name, status, detail, fixHint})
	}

	if !gitsync.IsRepo(dir) {
		add("notes", "fail", dir+" is not a notes repository", "gitmind setup")
		return cs
	}
	add("notes", "ok", fmt.Sprintf("%s (%d notes)", dir, countNotes(dir)), "")
	if app, err := memory.Open(dir, log.New(io.Discard, "", 0)); err != nil {
		add("index", "fail", err.Error(), "gitmind reindex")
	} else {
		app.Close()
		add("index", "ok", "search index opens", "")
	}

	r := &gitsync.Repo{Dir: dir}
	reachable := false
	if remote := r.Remote(ctx); remote == "" {
		add("remote", "warn", "no remote: notes exist only on this computer", "gitmind setup --github")
	} else {
		add("remote", "ok", displayRemote(remote), "")
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := r.CheckRemote(rctx)
		cancel()
		if err != nil {
			msg := lastLine(err.Error())
			hint := "check your network, then run gitmind sync"
			if l := strings.ToLower(msg); strings.Contains(l, "token") || strings.Contains(l, "authentication") || strings.Contains(l, "denied") || strings.Contains(l, "could not read") || strings.Contains(l, "403") || strings.Contains(l, "401") {
				hint = "gitmind setup --github (logs in again; keeps your notes)"
			}
			add("login", "fail", "can't reach the remote: "+msg, hint)
		} else {
			reachable = true
			add("login", "ok", "the remote answers and accepts this machine's login", "")
		}
		if n := r.Unpushed(ctx); n > 0 {
			if fix && reachable {
				if _, err := (&gitsync.Repo{Dir: dir}).Sync(ctx, "gitmind: doctor sync"); err == nil {
					n = r.Unpushed(ctx)
				}
			}
			if n > 0 {
				add("unpushed", "warn", fmt.Sprintf("%d commits are not on the remote yet", n), "gitmind sync")
			} else {
				add("unpushed", "ok", "pushed the waiting commits", "")
			}
		} else {
			add("unpushed", "ok", "everything is pushed", "")
		}
	}
	if since, reason, ok := memory.ReadSyncStatus(dir); ok {
		add("sync", "warn", fmt.Sprintf("failing since %s: %s", since.Format(time.DateOnly), reason), "run gitmind sync to see the error")
	} else {
		add("sync", "ok", "the last sync worked", "")
	}

	for _, name := range []string{"write.lock", "git.lock"} {
		lctx, cancel := context.WithTimeout(ctx, time.Second)
		unlock, err := lockfile.Lock(lctx, filepath.Join(dir, ".gitmind", name))
		cancel()
		if err != nil {
			add(name, "warn", "held by another process for over a second"+lockHolders(dir, name), "wait, or restart the agent sessions listed below")
			continue
		}
		unlock()
		add(name, "ok", "free", "")
	}

	if runtime.GOOS != "windows" {
		cs = append(cs, processChecks()...)
	}

	if home, err := os.UserHomeDir(); err == nil {
		if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
			if data, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); !strings.Contains(string(data), allowRule) {
				add("claude-code", "warn", "Claude Code will ask before every gitmind command", "gitmind agents")
			} else {
				add("claude-code", "ok", "allowed to run gitmind commands", "")
			}
		}
	}
	if _, err := exec.LookPath("gitmind"); err != nil {
		add("path", "warn", "gitmind isn't on PATH, so agents and hooks can't run it", "add its folder to PATH")
	}
	uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if r, newer, err := update.New(version).Latest(uctx); err == nil {
		if newer {
			add("version", "warn", fmt.Sprintf("%s is available (this is %s)", r.Tag, version), "gitmind update")
		} else {
			add("version", "ok", version+" is the latest", "")
		}
	}
	return cs
}

func countNotes(dir string) (n int) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case p != dir && strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return filepath.SkipDir
			}
		case !d.IsDir() && strings.HasSuffix(d.Name(), ".md"):
			n++
		}
		return nil
	})
	return n
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	return s[:min(len(s), 200)]
}

// lockHolders names the processes holding a lock file, where lsof can tell.
func lockHolders(dir, name string) string {
	out, err := exec.Command("lsof", "-t", filepath.Join(dir, ".gitmind", name)).Output()
	if err != nil || len(out) == 0 {
		return ""
	}
	return " (pids " + strings.Join(strings.Fields(string(out)), ", ") + ")"
}

type process struct {
	pid, ppid int
	age       time.Duration
	command   string
}

// parseEtime reads ps's elapsed time: [[dd-]hh:]mm:ss.
func parseEtime(s string) time.Duration {
	var days int
	if d, rest, ok := strings.Cut(s, "-"); ok {
		days, _ = strconv.Atoi(d)
		s = rest
	}
	parts := strings.Split(s, ":")
	secs := 0
	for _, p := range parts {
		n, _ := strconv.Atoi(p)
		secs = secs*60 + n
	}
	return time.Duration(days)*24*time.Hour + time.Duration(secs)*time.Second
}

func listProcesses() []process {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,etime=,command=").Output()
	if err != nil {
		return nil
	}
	var ps []process
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		ps = append(ps, process{pid, ppid, parseEtime(f[2]), strings.Join(f[3:], " ")})
	}
	return ps
}

// processChecks finds gitmind servers older than the installed binary, which
// still run the old code, and git network operations that have run too long.
func processChecks() []check {
	var cs []check
	var installed time.Time
	if exe, err := currentExe(); err == nil {
		if info, err := os.Stat(exe); err == nil {
			installed = info.ModTime()
		}
	}
	var old, stuck []string
	for _, p := range listProcesses() {
		f := strings.Fields(p.command)
		base := filepath.Base(f[0])
		switch {
		case base == "gitmind" && p.pid != os.Getpid() && (len(f) == 1 || f[1] == "serve" || strings.HasPrefix(f[1], "-")):
			if !installed.IsZero() && time.Now().Add(-p.age).Before(installed) {
				old = append(old, fmt.Sprintf("%d (up %s)", p.pid, humanAge(p.age)))
			}
		case p.age > 5*time.Minute && (strings.Contains(p.command, "git-upload-pack") || strings.Contains(p.command, "git-receive-pack") ||
			base == "git-remote-https" || (base == "git" && len(f) > 1 && (f[1] == "fetch" || f[1] == "push" || f[1] == "pull" || f[1] == "ls-remote"))):
			stuck = append(stuck, fmt.Sprintf("%d (%s, running %s)", p.pid, base, humanAge(p.age)))
		}
	}
	if len(old) > 0 {
		cs = append(cs, check{"old-servers", "warn", fmt.Sprintf("%d gitmind processes started before the installed version: %s", len(old), strings.Join(old, ", ")), "quit and restart your Claude Code / Codex sessions"})
	} else {
		cs = append(cs, check{"old-servers", "ok", "no gitmind process older than the installed version", ""})
	}
	if len(stuck) > 0 {
		cs = append(cs, check{"stuck-git", "warn", "git network operations running over 5 minutes: " + strings.Join(stuck, ", "), "kill those pids (kill PID); the next sync retries"})
	}
	return cs
}

// humanAge writes a duration as "39m", "6h30m" or "12d".
func humanAge(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours())/24)
	case d >= time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
