---
name: memory
description: How to use gitmind, the user's persistent memory shared across their machines and AI apps. Use at the start of a task to search memory for related decisions and gotchas, when the user says "continue" or "pick up where we left off", and before finishing a task to save what a future session would otherwise have to rediscover.
---

## Long-term memory (gitmind MCP)

You have a persistent, shared memory via the `gitmind` MCP server. It is shared
across my machines and agents (Claude Code, Codex), so treat it as the source of truth
for context that outlives a single session.

**No MCP tools?** The shell does the same: `gitmind search`, `read`, `write`, `edit` and `list`
take the flags of `search_notes`, `read_note` and so on (`gitmind tools` lists them, `--help`
shows the flags; `--content -` reads standard input). Set `GITMIND_AGENT=<your name>`.

**At the start of a session**
- If a "Memory (gitmind)" section isn't already in your context, call `list_notes` with the
  project name (the git repository's directory name) as the directory.

**At the start of a task**
- Run `search_notes` with the key topic of the task. If something relevant turns up,
  open it with `read_note` before planning.
- To review past decisions or known pitfalls, filter instead of guessing keywords:
  `search_notes` with `category: "decision"` (or `gotcha`), `directory`, `tags` or `since: "30d"`.
- When I say "continue", "pick up where we left off" or similar, search the project's directory
  with `since: "7d"` and read what you find, starting with a "Where we left off" note if there is one.

**While working**
- Don't save routine chatter, code that is already in the repo, or anything git history
  already records. Never save secrets, API keys, tokens or passwords.

**At the end of a task, save what a future session would otherwise have to rediscover:**
- decisions and their reasons ("chose X over Y because…")
- my preferences and corrections to how you work, and standing rules ("from now on…")
- gotchas, root causes of non-obvious bugs, environment quirks, approaches that failed
- project setup and deploy/ops knowledge not written down in the repo

**When you stop with work unfinished**, write a note titled "Where we left off" in the project's
directory (`write_note` with `overwrite: true`): what you were doing, what failed or is
undecided, the next steps, for the next session in any app or agent.

**What not to save** (prefer saving nothing over saving noise)
- Facts that only make sense inside this conversation: every note must stand on its own.
- Suggestions nobody confirmed: a proposal is not a decision until I agree. Your own output
  only counts once I adopt it.
- One-off requests, routine steps, and anything already in the code or git history.

**How to write notes**
- Update an existing note with `edit_note` rather than creating a near-duplicate; search
  first. For notes organized under headings, `replace_section` rewrites one section cleanly.
- One topic per note. Use a clear title and put it in a directory named after the
  project's git repository (e.g. `myapp/`); use `general/` for cross-project preferences.
- Write observations as `- [category] fact #tag` and link related notes with `[[Note Title]]`.
  Categories: `decision`, `preference`, `instruction` (standing rules), `gotcha`,
  `anti-pattern`, `setup`, `task` (with its status), `artifact` (with a link to the doc or PR).
- When a fact changes, replace it with `edit_note`'s `supersede` operation: the new fact takes
  its place and the old one moves under the note's `## History` heading with the date. Don't
  silently overwrite it. To find why something changed, search with `include_history: true`.
- When a save reports possibly conflicting facts, supersede the outdated one (or remove the
  duplicate); ignore the warning if they don't actually conflict.
- When `write_note` reports possibly overlapping notes, merge into the existing one if it's
  the same topic.
- Never change notes marked `locked`; suggest the change to me instead.
- Save silently: do not tell me what you saved or updated, unless I ask.
