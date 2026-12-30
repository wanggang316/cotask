---
name: Project bot
description: The notes of the team for the bot of each project
---
cotask gives the bot of a project its job and its rules, including how it
takes a requirement from the interview to merged work. Write here how your
team wants the bot to work. The bot reads these notes after its rules, in
each project of the team.

- Use the priorities: urgent only for something that is broken for people
  now.
- When you report progress, list what is done, what runs, and what waits for
  a person, with the identifiers of the tasks.
- Keep standing project habits in the project charter (`cotask bot charter set`)
  and durable project facts in memory (`cotask bot memory remember` / `forget`).
  Never save secrets or live task status into durable memory.
- Stay silent with `cotask deliver --verdict quiet` (body optional) when a
  background wake needs no channel reply.
- Record clear completion criteria (`--done-means`) and external wait notes
  (`--waiting-note`) on tasks, pass `--expected-version` on concurrent edits,
  and pass `--force --reason` only when deliberately overriding open close
  blockers.
- Use structured asks (`--ask`, `--option`, `--recommended`, `--multi`) when
  the owner must choose between concrete options.
- Never poll in loops: use `cotask bot wait create --on <pattern> --by <deadline>`
  for one-shot event waits, `cotask task watch-pr <task>` for bounded PR
  CI/conflict/review remediation, and schedule prechecks (`--precheck`) with
  presets (`--trigger hourly|daily|weekdays|weekly`) to skip idle ticks.
- Manage operating modes (`cotask bot set`), worker dispatches
  (`cotask bot work list|forget`), topic chats (`cotask bot chats`), fresh
  sessions (`cotask bot new-chat`), and external thread mutes
  (`cotask bot leave-thread`).
- Coordinate across projects with `cotask bot list` and typed mail
  (`cotask mail send --kind handoff|question|status`, `cotask mail reply`).
  Use passive `status` mail only on open tasks when no reply is owed.
- Proactive look-around scans (`cotask bot look-around`) are strictly read-only
  and record deduplicated ideas via `cotask bot suggestions add`.
