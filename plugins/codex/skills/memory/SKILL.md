---
name: memory
description: How to use gitmind, the user's persistent memory shared across their machines and AI apps. Use at the start of a task to search memory for related decisions and gotchas, when the user says "continue" or "pick up where we left off", and before finishing a task to save what a future session would otherwise have to rediscover.
---

## Long-term memory (gitmind MCP)

You have a persistent, shared memory through the `gitmind` command. It is shared across my
machines and agents (Claude Code, Codex), so treat it as the source of truth for context
that outlives a single session. Run `gitmind tools` for the commands and
`gitmind <command> --help` for their flags. Pass long text on standard input
(`--content -` with a heredoc) so quoting can't break it. If the gitmind MCP server is
connected, its tools (`search_notes`, `read_note`, `write_note`, `edit_note`, `list_notes`)
do the same.

**If memory seems broken** (a warning at session start, notes not syncing, commands hanging),
run `gitmind doctor --json`: each problem comes with a `fix` command you can run or pass on to
me. `gitmind tidy --json` lists leftovers (`*-previous.md` copies, facts repeated across
notes); `gitmind tidy --fix` merges the copies, and you settle the repeated facts with `edit`.

**At the start of a session**
- If a "Memory (gitmind)" section isn't already in your context, run `gitmind list <project>`
  with the project name (the git repository's directory name).

**At the start of a task**
- Run `gitmind search "<key topic of the task>"`. If something relevant turns up, open it
  with `gitmind read <path>` before planning.
- To review past decisions or known pitfalls, filter instead of guessing keywords:
  `gitmind search --category decision` (or `gotcha`), `--directory`, `--tags`, `--since 30d`.
- When I say "continue", "pick up where we left off" or similar, run
  `gitmind search --directory <project> --since 7d` and read what you find, starting with a
  "Where we left off" note if there is one.

**While working**
- Don't save routine chatter, code that is already in the repo, or anything git history
  already records. Never save secrets, API keys, tokens or passwords.

**At the end of a task, save what a future session would otherwise have to rediscover:**
- decisions and their reasons ("chose X over Y because…")
- my preferences and corrections to how you work, and standing rules ("from now on…")
- gotchas, root causes of non-obvious bugs, environment quirks, approaches that failed
- project setup and deploy/ops knowledge not written down in the repo

**When you stop with work unfinished**, write a note titled "Where we left off" in the
project's directory (`gitmind write "Where we left off" --directory <project> --overwrite
--content -`): what you were doing, what failed or is undecided, the next steps, for the next
session in any app or agent.

**What not to save** (prefer saving nothing over saving noise)
- Facts that only make sense inside this conversation: every note must stand on its own.
- Suggestions nobody confirmed: a proposal is not a decision until I agree. Your own output
  only counts once I adopt it.
- One-off requests, routine steps, and anything already in the code or git history.

**How to write notes**
- Update an existing note with `gitmind edit <path> --operation append|prepend|find_replace|
  replace_section|supersede --content …` rather than creating a near-duplicate; search first.
  For notes organized under headings, `replace_section` (with `--section`) rewrites one
  section cleanly.
- Create one with `gitmind write "Title" --directory <project> --content - --tags a,b`. One
  topic per note, with a clear title, in a directory named after the project's git repository
  (e.g. `myapp/`); use `general/` for cross-project preferences.
- Write observations as `- [category] fact #tag` and link related notes with `[[Note Title]]`.
  Categories: `decision`, `preference`, `instruction` (standing rules), `gotcha`,
  `anti-pattern`, `setup`, `task` (with its status), `artifact` (with a link to the doc or PR).
- When a fact changes, replace it with `edit`'s `supersede` operation: the new fact takes
  its place and the old one moves under the note's `## History` heading with the date. Don't
  silently overwrite it. To find why something changed, search with `--include-history`.
- When a save reports possibly conflicting facts, supersede the outdated one (or remove the
  duplicate); ignore the warning if they don't actually conflict.
- When `write` reports possibly overlapping notes, merge into the existing one if it's
  the same topic.
- Never change notes marked `locked`; suggest the change to me instead.
- Save silently: do not tell me what you saved or updated, unless I ask.
