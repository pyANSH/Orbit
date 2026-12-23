# Routines that report to Orbithread

Cloud routines, such as a Claude routine or a ChatGPT scheduled task, run on a schedule while your PC sleeps. They
can't reach Orbithread directly, and they don't need to. Each run writes one Markdown file into your vault's
`Agents/Reports/` folder through Google Drive. Every morning Orbithread reads that folder and sends you one digest:
*"Daily digest: 4 reports, 2 need you"* ([NOTES.md 6.1](NOTES.md#61-daily-digest)).

```
Claude / ChatGPT routine ──writes .md──▶ My Drive/Orbit Vault/Agents/Reports/
                                                   │  Google Drive for desktop
                                                   ▼
                                        Orbithread vault on your PC ──08:00──▶ digest on every device
```

## Set it up once

1. **Store the vault in Google Drive.** On each PC go to Orbithread → Settings → Notes → **Store in Google Drive**. The
   vault moves to `My Drive/Orbit Vault` ([NOTES.md 7](NOTES.md#7-google-drive)).
2. **Connect Google Drive to the AI app** that runs the routine (Claude: Settings → Connectors → Google Drive).
3. **Add the prompt below** to the end of every routine.
4. **Optional: change the digest time.** It goes out at 08:00 by default. Set `vault.digestAt` to `"HH:MM"`, or to
   `"off"` to turn it off.

The routine needs to be able to *create* files in Drive. Claude's Google Drive connector can. If a ChatGPT plan's
Drive connector can only read, run the write from a Claude routine instead.

## The report format

One file per run, named `YYYY-MM-DD HHMM <routine name>.md`, in `Orbit Vault/Agents/Reports/`:

```markdown
---
agent: Claude routine
routine: Inbox triage
status: success
needs_you: true
created: 2026-12-18T06:00
tags: [agent-report]
---
# Inbox triage

3 invoices need your approval before noon.

## Done
- Sorted 42 emails; archived 30 newsletters.

## Needs you
- Approve invoices from Acme, Globex and Initech.
```

| Field | Values | Used for |
|---|---|---|
| `agent` | Who ran it: `Claude routine`, `ChatGPT task` | Shown beside the report in the digest |
| `routine` | The routine's name | Shown when `agent` is missing |
| `status` | `success`, `partial`, `failed`, `blocked` | Without `needs_you`, anything except `success` counts as needing you |
| `needs_you` | `true` or `false` | Puts the report under **Needs you** |
| `created` | `YYYY-MM-DDTHH:MM`, local time | Which day's digest it joins |

The first line of prose under the title is what the digest shows, so make it the one-sentence result.

## Prompt to add to a routine

Copy this to the end of any routine's instructions:

```text
When you finish, save a report for Orbithread in Google Drive. Do this every run, even when there was nothing to do.

- Folder: "My Drive/Orbit Vault/Agents/Reports/". If it doesn't exist, create it.
- File name: "<YYYY-MM-DD HHMM> <routine name>.md", using the local time this run started.
- Create a plain text file with mimeType text/markdown. Never create a Google Doc, never edit or delete any other
  file, and never overwrite: if the name is taken, add " 2".
- Content, exactly in this shape:

---
agent: Claude routine
routine: <routine name>
status: <success | partial | failed | blocked>
needs_you: <true only if I must decide or do something; otherwise false>
created: <YYYY-MM-DDTHH:MM, local time>
tags: [agent-report]
---
# <routine name>

<One sentence: the result, or what you need from me. This line appears in my digest.>

## Done
- <what you did, with numbers>

## Needs you
- <each decision or action for me, with a deadline if there is one; leave this section out when needs_you is false>

Keep the whole report under 300 words. Don't include passwords, codes or full email bodies.
```

## Prompt to build a new routine

To make a new routine, paste this into Claude (or ChatGPT) and fill in the first two lines:

```text
Build me a scheduled routine.
Goal: <what it should check or do, e.g. "triage my Gmail inbox and flag what needs me">
Schedule: <when, e.g. "every day at 06:00">

Write the routine's full instructions: the steps, which connectors it uses (and only those), what counts as
"needs me", and what it must never do (no sending, deleting or paying without asking me). End the instructions
with the "Report for Orbithread" block below, unchanged. Then set the routine up on the schedule, or tell me exactly
where to paste it if you can't.

Report for Orbithread:
<paste the "Prompt to add to a routine" block from this page>
```

## Routine ideas

- **Inbox triage** (06:00): sort the inbox and list what needs a reply today.
- **Calendar prep** (07:00): what's on today, with notes for each meeting.
- **Repo watch** (07:30): failed CI runs, PRs waiting on your review, and new issues since yesterday.
- **Money check** (Mondays): unusual charges and bills due this week.
