// Command gitmind is a git-backed memory server for coding agents. It runs
// as a local MCP server over stdio and keeps notes in sync between machines
// through a git remote such as a private GitHub repository.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dunkbing/gitmind/internal/cloud"
	"github.com/dunkbing/gitmind/internal/github"
	"github.com/dunkbing/gitmind/internal/gitsync"
	"github.com/dunkbing/gitmind/internal/index"
	"github.com/dunkbing/gitmind/internal/memory"
	"github.com/dunkbing/gitmind/internal/notes"
	"github.com/dunkbing/gitmind/internal/server"
	"github.com/dunkbing/gitmind/internal/update"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "0.1.0-dev"

const usage = `gitmind: git-backed memory for coding agents

Usage:
  gitmind [--dir DIR] [--sync-interval 3m] [command] [args]

Commands:
  setup              choose where to keep your notes (gitmind.app, GitHub, a
                     self-hosted server, or this computer) and connect them
                       --server URL    a self-hosted gitmind server instead
                                       (or set GITMIND_SERVER)
                       --workspace S   a team workspace (default: personal)
                       --github        sync with a private repository on your
                                       GitHub account instead of a server
                       --local         keep notes on this computer only
                       --repo NAME     with --github: NAME or OWNER/NAME
                                       (default gitmind-notes)
                       --public        with --github: create it public
                     Without these, setup asks where to keep the notes. It then
                     offers to add gitmind to Claude Code and Codex, and to
                     import Claude Code's memories (--yes accepts, --no-agents
                     skips).
  agents             add gitmind to Claude Code (its plugin: MCP server, hooks,
                     memory skill) and Codex (MCP server, instructions);
                     offer to remove an older Claude Code setup and to import
                     Claude Code's memories (asks first; --yes)
  import claude-code copy the memories Claude Code saved on this machine
                     (~/.claude/projects/*/memory) into gitmind, one note each,
                     in their project's directory
                       --dry-run       only list what would be imported
                       --yes           don't ask
  auth login|status|logout
                     manage the GitHub login used by setup --github
  serve              run the MCP server on stdio (default)
  context            print memory for the current project, for a SessionStart
                     hook (reads the hook's JSON from stdin when piped)
                       --cwd DIR       project directory (default: hook cwd, else .)
                       --project NAME  memory directory to use instead
                       --budget BYTES  rough size limit (default 8000)
  doctor             check what could keep notes from syncing: the notes folder,
                     the remote login, unpushed commits, locks, stale gitmind
                     processes and stuck git, agent setup, and the version;
                     prints each problem with its fix, exits 1 on a failure
                       --json          machine-readable, for agents
                       --fix           retry the sync when commits are waiting
  tidy               find "-previous.md" leftovers and facts written in several
                     notes; --fix merges the leftovers, --json is for agents
  init [REMOTE]      create the notes repository, cloning REMOTE when given;
                     on an existing repository, adds REMOTE as origin
  sync               commit local edits, pull and push
  reindex            rebuild the search index from the notes on disk
  search|read|write|edit|list
                     the same tools agents get over MCP, usable from a shell
                     without setting up MCP; "gitmind tools" lists them, and
                     any of them takes --help (flags) and --json (raw result):
                       gitmind search "bun" --directory myapp --since 30d
                       echo "- [decision] use bun" | gitmind write "Stack" --directory myapp --content -
                       gitmind edit myapp/stack --operation append --content "- [gotcha] ..."
                     set GITMIND_AGENT=name to put the agent's name in commits
  recent [N]         list the N most recently changed notes (default 10)
  update [--check]   update gitmind to the latest release (--check only reports)
  version            print the version

The notes directory defaults to $GITMIND_DIR, or ~/.gitmind.
`

func main() {
	log.SetFlags(0)
	log.SetPrefix("gitmind: ")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	if exe, err := currentExe(); err == nil {
		update.CleanUp(exe)
	}
	dir := flag.String("dir", defaultDir(), "notes repository directory")
	interval := flag.Duration("sync-interval", 3*time.Minute, "how often serve syncs in the background (0: only at startup)")
	flag.Parse()

	cmd, args := "serve", flag.Args()
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first Ctrl+C cancels ctx so commands can stop cleanly; after that
	// the default handling is back, so a second one always quits.
	context.AfterFunc(ctx, stop)

	var err error
	switch cmd {
	case "serve":
		err = serve(ctx, *dir, *interval)
	case "context":
		sessionContext(*dir, args)
	case "nudge":
		// Removed: the Stop hook earlier setups installed still calls it, so
		// it stays as a command that does nothing.
	case "auth":
		err = authCmd(ctx, args)
	case "setup":
		err = setupCmd(ctx, *dir, args)
	case "update":
		fs := flag.NewFlagSet("update", flag.ExitOnError)
		check := fs.Bool("check", false, "only report whether an update is available")
		fs.Parse(args)
		err = updateCmd(ctx, *check)
	case "agents":
		fs := flag.NewFlagSet("agents", flag.ExitOnError)
		yes := fs.Bool("yes", false, "make every change without asking")
		fs.Parse(args)
		var a *agentSetup
		if a, err = newAgentSetup(*dir, *yes); err == nil {
			err = a.Run(ctx)
		}
	case "credential":
		// git credential helper protocol; see credentialHelperConfig.
		if len(args) > 0 {
			err = credentialHelper(ctx, args[0])
		}
	case "import":
		err = importCmd(ctx, *dir, args)
	case "init":
		err = initRepo(ctx, *dir, args)
	case "sync":
		err = withApp(*dir, func(app *memory.App) error {
			res, err := app.Sync(ctx)
			fmt.Println(res)
			return err
		})
	case "reindex":
		err = reindex(*dir)
	case "search", "read", "write", "edit", "list":
		err = toolCmd(ctx, *dir, cmd, args)
	case "tools":
		toolsCmd()
	case "tidy":
		err = tidyCmd(ctx, *dir, args, os.Stdout)
	case "doctor":
		err = doctorCmd(ctx, *dir, args, os.Stdout)
	case "recent":
		n := 10
		if len(args) > 0 {
			if n, err = strconv.Atoi(args[0]); err != nil {
				log.Fatalf("recent: %q is not a number", args[0])
			}
		}
		err = withApp(*dir, func(app *memory.App) error {
			hits, err := app.Index.Recent(n)
			printHits(hits)
			return err
		})
	case "version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if errors.Is(err, errChecksFailed) {
		os.Exit(1)
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr)
		os.Exit(130) // interrupted (Ctrl+C), like other CLIs
	}
	if err != nil {
		log.Fatal(err)
	}
}

func serve(ctx context.Context, dir string, interval time.Duration) error {
	if !gitsync.IsRepo(dir) {
		log.Printf("creating a local notes repository at %s; run `gitmind init REMOTE` to sync it", dir)
		if err := gitsync.Init(ctx, dir, ""); err != nil {
			return err
		}
	}
	app, err := memory.Open(dir, log.Default())
	if err != nil {
		return err
	}
	defer app.Close()
	app.StartAutoSync(interval)
	var opts []server.Option
	if remote := cloudSearch(ctx, dir); remote != nil {
		opts = append(opts, server.WithRemoteSearch(remote))
	}
	return server.New(app, version, opts...).Run(ctx, &mcp.StdioTransport{})
}

// cloudSearch returns semantic search through gitmind cloud when the notes
// repository syncs with a cloud workspace this machine is signed in to.
func cloudSearch(ctx context.Context, dir string) server.RemoteSearch {
	c, err := cloud.Load()
	if err != nil || c.GitURL == "" || c.Workspace == "" {
		return nil
	}
	trim := func(u string) string { return strings.TrimSuffix(strings.TrimRight(u, "/"), ".git") }
	if trim((&gitsync.Repo{Dir: dir}).Remote(ctx)) != trim(c.GitURL) {
		return nil
	}
	return func(ctx context.Context, in server.SearchArgs) ([]index.Hit, error) {
		hits, err := c.Search(ctx, c.Workspace, cloud.SearchArgs{
			Query: in.Query, Directory: in.Directory, Tags: in.Tags, Category: in.Category, Since: in.Since,
			Before: in.Before, Limit: in.Limit, Mode: in.Mode, IncludeHistory: in.IncludeHistory,
		})
		if err != nil {
			return nil, err
		}
		out := make([]index.Hit, len(hits))
		for i, h := range hits {
			out[i] = index.Hit{Path: h.Path, Title: h.Title, Tags: h.Tags, Modified: time.UnixMilli(h.Updated), Summary: h.Summary, Snippet: h.Snippet, Pinned: h.Pinned, Observations: h.Observations, History: h.History}
		}
		return out, nil
	}
}

// sessionContext prints the project's memory for a SessionStart hook. It
// never fails: a broken memory must not block an agent session, so problems
// go to stderr and the command exits 0 with whatever it could produce.
func sessionContext(dir string, args []string) {
	fs := flag.NewFlagSet("context", flag.ExitOnError)
	cwd := fs.String("cwd", "", "project directory")
	project := fs.String("project", "", "memory directory to use")
	budget := fs.Int("budget", 8000, "rough size limit in bytes")
	fs.Parse(args)

	if *cwd == "" {
		var input struct {
			Cwd string `json:"cwd"`
		}
		json.Unmarshal(hookInput(), &input)
		*cwd = input.Cwd
	}
	if *cwd == "" {
		*cwd, _ = os.Getwd()
	}
	name := *project
	if name == "" {
		name = memory.ProjectName(*cwd)
	} else if clean, err := notes.CleanDir(name); err == nil {
		name = clean
	}
	if !gitsync.IsRepo(dir) {
		log.Printf("no notes repository at %s; run `gitmind init`", dir)
		return
	}
	app, err := memory.Open(dir, log.Default())
	if err != nil {
		log.Print(err)
		return
	}
	defer app.Close()

	// Pull first so the session starts with notes saved on other machines,
	// but don't hold the session up for long.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	if _, err := app.Sync(ctx); err != nil {
		log.Printf("sync failed, showing local notes: %v", err)
	}
	cancel()

	out, err := app.SessionContext(name, *budget)
	if err != nil {
		log.Print(err)
		return
	}
	// Claude Code truncates hook output past 10,000 characters to a short
	// preview, so never let the context get there.
	if r := []rune(out); len(r) > hookOutputLimit {
		out = string(r[:hookOutputLimit]) + "\n… (truncated; use search_notes for more)\n"
	}
	fmt.Print(out)
}

const hookOutputLimit = 9500

// hookInput reads the JSON a Claude Code hook receives on stdin, if stdin is
// piped, giving up after two seconds.
func hookInput() []byte {
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return nil
	}
	done := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		done <- data
	}()
	select {
	case data := <-done:
		return data
	case <-time.After(2 * time.Second):
		return nil
	}
}

// credentialHelper answers git's credential requests: the cloud workspace's
// repository first, then github.com.
func credentialHelper(ctx context.Context, op string) error {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<16))
	if err != nil || op != "get" {
		return err
	}
	attrs := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			attrs[k] = v
		}
	}
	if answered, err := cloud.CredentialHelper(ctx, attrs, os.Stdout); answered || err != nil {
		return err
	}
	return github.CredentialHelper(op, bytes.NewReader(data), os.Stdout)
}

// updateCmd replaces this binary with the latest GitHub release.
func updateCmd(ctx context.Context, checkOnly bool) error {
	u := update.New(version)
	u.Progress = downloadBar()
	r, newer, err := u.Latest(ctx)
	if err != nil {
		return err
	}
	if !newer {
		fmt.Printf("gitmind %s is up to date (latest release: %s).\n", version, r.Tag)
		return nil
	}
	if checkOnly {
		fmt.Printf("gitmind %s is available (you have %s). Run `gitmind update` to install it.\n", r.Tag, version)
		return nil
	}
	exe, err := currentExe()
	if err != nil {
		return err
	}
	fmt.Printf("Updating gitmind %s → %s…\n", version, r.Tag)
	if err := u.Apply(ctx, r, exe); err != nil {
		return err
	}
	fmt.Printf("✓ Updated %s to %s. Restart Claude Code or Codex to use it there.\n", exe, r.Tag)
	return nil
}

func currentExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func initRepo(ctx context.Context, dir string, args []string) error {
	remote := ""
	if len(args) > 0 {
		remote = args[0]
	}
	if err := gitsync.Init(ctx, dir, remote); err != nil {
		return err
	}
	fmt.Printf("Notes repository ready at %s\n", dir)
	if remote == "" {
		fmt.Println("No remote yet: add one with `gitmind init git@github.com:you/notes.git` to sync between machines.")
	}
	return nil
}

// reindex deletes the index so Open rebuilds it from scratch.
func reindex(dir string) error {
	file := filepath.Join(dir, ".gitmind", "index.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(file + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return withApp(dir, func(app *memory.App) error {
		hits, err := app.Index.List("")
		fmt.Printf("Indexed %d notes.\n", len(hits))
		return err
	})
}

func withApp(dir string, fn func(*memory.App) error) error {
	app, err := memory.Open(dir, log.Default())
	if err != nil {
		return err
	}
	defer app.Close()
	return fn(app)
}

func printHits(hits []index.Hit) {
	if len(hits) == 0 {
		fmt.Println("No notes.")
	}
	for _, h := range hits {
		fmt.Printf("%s  %-40s  %s\n", h.Modified.Format("2006-01-02"), h.Path, h.Title)
		if h.Snippet != "" {
			fmt.Printf("            %s\n", strings.Join(strings.Fields(h.Snippet), " "))
		}
	}
}

func defaultDir() string {
	if d := os.Getenv("GITMIND_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".gitmind"
	}
	return filepath.Join(home, ".gitmind")
}
