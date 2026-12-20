package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strings"

	"github.com/dunkbing/gitmind/internal/memory"
	"github.com/dunkbing/gitmind/internal/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// verbs are the commands that run the same tools the MCP server offers, so
// an agent can use gitmind from a shell without setting up MCP. The second
// value names the argument a bare word fills in (`gitmind read my-note`).
var verbs = map[string]struct{ tool, positional, summary string }{
	"search": {"search_notes", "query", "Find notes by words, tags, category or date"},
	"read":   {"read_note", "identifier", "Read a note by path or title, with its backlinks"},
	"write":  {"write_note", "title", "Create a note"},
	"edit":   {"edit_note", "identifier", "Append to, replace in or supersede facts of a note"},
	"list":   {"list_notes", "directory", "List notes, optionally under one directory"},
}

// toolCmd runs one tool in-process, through the MCP server's own handlers, so
// the CLI and the MCP tools can never disagree. Flags come from the tool's
// input schema.
func toolCmd(ctx context.Context, dir, verb string, args []string) error {
	v := verbs[verb]
	app, err := memory.Open(dir, log.New(io.Discard, "", 0))
	if err != nil {
		return err
	}
	defer app.Close()
	app.SetClient(agentName())
	var opts []server.Option
	if remote := cloudSearch(ctx, dir); remote != nil {
		opts = append(opts, server.WithRemoteSearch(remote))
	}
	ct, st := mcp.NewInMemoryTransports()
	if _, err := server.New(app, version, opts...).Connect(ctx, st, nil); err != nil {
		return err
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: agentName(), Version: version}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return err
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	var tool *mcp.Tool
	for _, t := range tools.Tools {
		if t.Name == v.tool {
			tool = t
		}
	}
	if tool == nil {
		return fmt.Errorf("the %s tool is missing", v.tool)
	}
	props, required := schemaOf(tool)

	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the raw result as JSON")
	getters := map[string]func() any{}
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := props[name]
		desc := p.Description
		if required[name] {
			desc += " (required)"
		}
		flagName := strings.ReplaceAll(name, "_", "-")
		switch p.Type {
		case "string":
			s := fs.String(flagName, "", desc+`; "-" reads standard input`)
			getters[name] = func() any {
				if *s == "-" {
					data, _ := io.ReadAll(os.Stdin)
					return string(data)
				}
				return *s
			}
		case "integer":
			n := fs.Int(flagName, 0, desc)
			getters[name] = func() any { return *n }
		case "boolean":
			b := fs.Bool(flagName, false, desc)
			getters[name] = func() any { return *b }
		case "array":
			var l stringList
			fs.Var(&l, flagName, desc+"; repeat or comma-separate")
			getters[name] = func() any { return []string(l) }
		}
	}
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "gitmind %s: %s\n\nUsage: gitmind %s [flags]", verb, tool.Description, verb)
		if v.positional != "" {
			fmt.Fprintf(os.Stderr, " [%s]", strings.ToUpper(v.positional))
		}
		fmt.Fprintln(os.Stderr, "\n\nFlags:")
		fs.VisitAll(func(f *flag.Flag) {
			fmt.Fprintf(os.Stderr, "  --%s\n      %s\n", f.Name, f.Usage)
		})
	}

	// Flags may come before or after the bare words.
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if args = fs.Args(); len(args) == 0 {
			break
		}
		words, args = append(words, args[0]), args[1:]
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	call := map[string]any{}
	for name, get := range getters {
		if given[strings.ReplaceAll(name, "_", "-")] {
			call[name] = get()
		}
	}
	if len(words) > 0 && v.positional != "" {
		if _, set := call[v.positional]; set {
			return fmt.Errorf("give the %s once: as a bare word or with --%s", v.positional, v.positional)
		}
		call[v.positional] = strings.Join(words, " ")
	} else if len(words) > 0 {
		return fmt.Errorf("unexpected argument %q (see `gitmind %s --help`)", words[0], verb)
	}
	for name := range required {
		if _, ok := call[name]; !ok {
			return fmt.Errorf("missing --%s (see `gitmind %s --help`)", strings.ReplaceAll(name, "_", "-"), verb)
		}
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: v.tool, Arguments: call})
	if err != nil {
		return err
	}
	if *asJSON {
		out, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(out))
	} else {
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				fmt.Println(strings.TrimRight(tc.Text, "\n"))
			}
		}
	}
	if res.IsError {
		os.Exit(1)
	}
	return nil
}

// agentName is who made a change, for commit messages: GITMIND_AGENT when an
// agent sets it, "claude-code" inside Claude Code's shell, else "gitmind-cli".
func agentName() string {
	switch {
	case os.Getenv("GITMIND_AGENT") != "":
		return os.Getenv("GITMIND_AGENT")
	case os.Getenv("CLAUDECODE") == "1":
		return "claude-code"
	}
	return "gitmind-cli"
}

// toolsCmd lists the commands, like `cf` lists its services.
func toolsCmd() {
	names := make([]string, 0, len(verbs))
	for n := range verbs {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Println("Commands that read and write notes (add --help to any for its flags, --json for raw output):")
	for _, n := range names {
		fmt.Printf("  %-8s %s\n", n, verbs[n].summary)
	}
}

type schemaProp struct {
	Type        string
	Description string
}

// schemaOf reads a tool's input schema: property types and descriptions, and
// which properties are required.
func schemaOf(t *mcp.Tool) (map[string]schemaProp, map[string]bool) {
	raw, _ := json.Marshal(t.InputSchema)
	var s struct {
		Properties map[string]struct {
			Type        any    `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	json.Unmarshal(raw, &s)
	props := map[string]schemaProp{}
	for name, p := range s.Properties {
		props[name] = schemaProp{Type: baseType(p.Type), Description: p.Description}
	}
	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}
	return props, required
}

// baseType picks the real type out of "string" or ["null", "string"].
func baseType(t any) string {
	switch v := t.(type) {
	case string:
		return v
	case []any:
		for _, x := range v {
			if s, _ := x.(string); s != "null" {
				return s
			}
		}
	}
	return ""
}

// stringList is a repeatable flag that also accepts commas: --tags a,b.
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}

// downloadBar draws a progress bar on stderr as a download runs, or returns
// nil when stderr isn't a terminal (so logs and pipes stay clean).
func downloadBar() func(done, total int64) {
	info, err := os.Stderr.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	last, finished := -1, false
	mb := func(n int64) string { return fmt.Sprintf("%.1f", float64(n)/1e6) }
	return func(done, total int64) {
		if finished {
			return
		}
		if total <= 0 {
			if mbs := int(done >> 20); mbs != last {
				last = mbs
				fmt.Fprintf(os.Stderr, "\r  %s MB", mb(done))
			}
			return
		}
		pct := int(done * 100 / total)
		if pct == last && done < total {
			return
		}
		last = pct
		const width = 30
		filled := pct * width / 100
		fmt.Fprintf(os.Stderr, "\r  [%s%s] %3d%%  %s / %s MB", strings.Repeat("█", filled), strings.Repeat("░", width-filled), pct, mb(done), mb(total))
		if done >= total {
			finished = true
			fmt.Fprintln(os.Stderr)
		}
	}
}
