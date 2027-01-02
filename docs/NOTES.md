# Orbithread Notes

Orbithread Notes is a vault of Markdown notes and files that lives in a plain folder on each PC, stays in sync between
paired PCs, and that people (dashboard, phones) and AI agents (MCP) read and write. It is Obsidian compatible: open
the same folder in Obsidian and everything works both ways.

## 1. The vault

- Default folder: `Documents/Orbit Vault` (Settings → Notes changes it). A new vault starts with `Welcome.md`,
  `Inbox/`, `Files/` and `Databases/`.
- Notes are `.md` files. Optional YAML front matter holds **properties**; `tags` there and `#tags` in the text are
  tags (`#a/b` is nested; `tag:a` also matches `a/b`). `[[Note]]`, `[[Folder/Note|label]]`, `![[image.png]]` and
  relative `[text](Note.md)` are links; backlinks are computed. A `[[Note]]` in a property's text or list counts too
  (`company: "[[Acme]]"`, quoted, as Obsidian writes it), before the links of the text. The reading view shows a property that is only a
  date, or a date and time, as a date ("Dec 9, 10:30"; the year when it isn't this one).
- A link's target is looked for relative to the linking note's folder (`./` and `../` work, never out of the vault),
  then from the vault root, then (for `[[name]]`) as the shortest path with that name; each time as written first, then
  with `.md` (`[[Cal.com]]` finds `Cal.com.md`). A target starting with `./` or
  `../` is relative only. `[text](<a path with spaces>)` works too. A recorded meeting's note links its screenshots
  and transcript this way: `![Pricing slide](2026-12-09%20—%20Pricing%20review/shots/0007.jpg)` — the path relative to
  the note's folder, `/` between parts, and in each part a space written `%20`, `(` `%28`, `)` `%29`, `%` `%25`, `#`
  `%23`, `?` `%3F`, `<` `%3C`, `>` `%3E`, `"` `%22`.
- **Moving or renaming** a note or folder in Orbithread keeps the wikilinks to it working, in text and in properties:
  each one that would no longer find the note is rewritten. A link without a folder becomes the new file name, or the
  full path when that name leads elsewhere; a link with a folder becomes the full path (with `.md` only if it had it).
  `|label` and `#heading` stay, as do links that still find the note, links in code, `[text](Note.md)` links, and
  every other byte of the note. A name holding `#`, `[` or `]` can't be written in a wikilink: links to it stay as
  they were.
- In front matter a number with a leading `+`, or a 0 before another digit, is text (`phone: +15550100`); Orbithread
  writes such text quoted. Changing properties keeps the spelling of their names, a byte order mark and the line ends.
- The reading view shows a picture from the vault (`![caption](path)`, `![[image.png|caption]]`) where it is written:
  never wider than the text, its caption under it; a click opens it large. One that can't be loaded shows its caption.
  Web pictures (`https://…`) are never loaded: they stay links.
- **Download as PDF** (a note's "More" menu): the note as the reading view shows it, in a written report's type size,
  dark text on white paper edge to edge (A4, 18 / 16 mm margins, whatever the window's theme: the page paints its
  margins itself, `@page` in `lib/print.css`). Its properties are a few quiet lines under the title, each thing once:
  none whose text is the paragraph right under the title (a meeting's summary), one of two with the same value (a
  meeting's date and meeting), dates as the reading view shows them with the year. Links to the web stay links;
  links inside the vault and tags are plain text; a meeting's line of screenshot links is its count ("69
  screenshots, in shots/"). Pictures are loaded first, as wide as the text (at most 105 mm high), each with its
  caption; no picture, table row or task is cut across pages and no heading is left at the foot of one. Orbithread's
  window on Windows saves it to Downloads itself (`POST /api/app/pdf`, section 3)
  and says "Saved to Downloads" with **Show in folder**; anywhere else the browser's print window opens ("Save as
  PDF"). Not in Orbithread's Mac window (WKWebView can't print a page).
- The phones read the same paths and show the pictures in place (a tap opens one full screen); there, in
  `![[picture.png|300]]` a number after the bar is a size, not a caption.
- Files open inside Orbithread, by their extension (the same table on the PC, `lib/fileview.ts`, and on Android,
  `VaultFiles.kt`): pictures large; sound (wav, mp3, m4a, aac, ogg, opus, flac) and video (mp4, webm, mkv, mov) in
  a player with 1×, 1.5×, 2×; a PDF as pages; text and code (txt, log, csv, json, yaml, xml, …) as plain monospace
  text up to 2 MB; `.md` as a note. Anything else shows its name and size with **Download** (PC) or **Open with
  another app** and **Save to phone** (Android). In the reading view a link to a sound file gets a small player right
  at the link (a meeting's "My microphone", "The PC's sound"), and a link to a video, PDF or text file opens it in
  Notes; a link the PC couldn't resolve to such a file is looked for next to the note, as pictures are. Players are
  never part of Download as PDF.
- Any other file (images, PDFs, zips…) is a **file**. `Files/` is the shared drive: anything put there is on every
  paired PC.
- Names starting with `.` (`.orbit`, `.obsidian`, `.trash`, `.git`) are never listed, searched or synced. Deleting
  moves to `.trash/<date time>/…`.
- Writes from another device, an AI agent or sync (v5.1.1): a file they replace with other bytes is first moved to
  `.trash/<date time>/…` as a delete is, so it can be brought back. Edits in the dashboard on this PC replace the
  file as before (no copy per save). Orbithread empties its `.trash` folders after 30 days (counted at the earliest from
  the first time 5.1.1 tidied that `.trash`, noted in `.trash/.orbit-kept-since`, so what an older Orbithread kept for ever
  isn't lost at once). Its part of `.trash` holds at most 2 GB: at that, a write or delete from another device, an
  agent or sync that needs a copy there is refused (507 "The notes trash is full…") and nothing is removed for it,
  while a delete by the user on this PC goes on and removes the oldest dated folders to make room. Other apps'
  entries in `.trash` are left alone.
- They may not create `desktop.ini` or `autorun.inf` anywhere (403), and a file they write whose name runs code
  (the Downloads list `dangerousExt` in files.go: `.exe`, `.lnk`, `.url`, `.ps1`, `.py`…, plus `.search-ms`) gets
  the mark of the web, so Windows asks before running it. Names are kept: sync matches files by name.
- Paths are `/`-separated and relative to the vault. Windows-unsafe names are refused.

## 2. Databases

A database is a folder with `_database.json`:

```json
{ "name": "Tasks", "description": "…", "fields": [
  { "name": "status", "type": "select", "options": ["todo", "doing", "done"] },
  { "name": "due", "type": "date" }, { "name": "priority", "type": "number" } ] }
```

Field types: `text`, `number`, `date` (`2026-11-14` or `2026-11-14T09:30`), `checkbox`, `select`, `multi` (a list),
`url`. A field may have a `default` (text): a row added without naming the field gets it, as the field's type; one
sent as `null` stays empty. Changing a database without naming a field's `default` keeps it. Each row is a note directly in the folder (names starting with `_` aren't rows): its properties are the
fields, its body is the row's page, its title is the note's title. `title`, `path` and `mtime` are built-in fields.

Queries: `where` is a list of `{field, op, value}` (all must match). Ops: `eq`, `ne`, `gt`, `gte`, `lt`, `lte`
(numbers numerically, dates and text as text), `contains` (text contains / list holds), `in` (value is a list),
`exists`, `empty`. `sort` is a list of `{field, desc}` (default: newest first). `text` also requires words to appear.
`limit` ≤ 1000 (default 100). A query works on any folder, database or not.

## 3. HTTP API

Two mounts with the same handlers:

- `/api/vault/…` — the dashboard on this PC, and paired devices holding the **files** permission (`allow`; `ask`
  isn't prompted for background work: such devices get 403).
- `/api/x/v1/vault/…` — Orbithread's MCP server (`Orbit mcp`, docs/PROTOCOL.md 40) with its token: reads and writes.

Paths go in the `path` query parameter (URL-encoded). Errors are `{"error": "…"}` with 400 (bad path / input), 404,
409 (`ifHash` mismatch, or the name is taken), 413 (too big). A bad path: absolute, `.` / `..` or hidden (dot)
segments, control or bidi characters, `<>:"|?*`, a trailing space or dot, or a Windows device name (`con`, `nul`,
`com1`, `conin$`, … also with spaces after it).

| Method | Path | Body | Answer |
|---|---|---|---|
| GET | `/api/vault` | | `{root, id, notes, files, folders, bytes, sync: {on, peers: [{id, name, lastSync, lastError, pending}]}}` |
| GET | `/api/vault/tree` | | `{entries: [{path, kind: note\|file\|folder, size, mtime, title, tags, checklist?}]}` sorted by path. `checklist` (a checklist note, section 8): `{made, by, keep, expires, done, steps}`. Expired checklists are removed first (at most once a minute) |
| GET | `/api/vault/checklists` | | `{checklists: [Entry]}`: the live checklists (section 8), newest first, each with its `checklist` |
| GET | `/api/vault/note?path=` | | Note: `{path, title, content, props, propOrder, tags, links: [{target, path}], backlinks: [{path, title}], hash, size, mtime}` |
| PUT | `/api/vault/note?path=` | `{content, ifHash?}` | Note. `ifHash`: `""` overwrite, `"new"` must not exist, else the hash read (409 if changed) |
| POST | `/api/vault/append?path=` | `{text}` | Note (created if missing) |
| PATCH | `/api/vault/props?path=` | `{props, body?, ifHash?}` | Note. `props` merge into front matter; `null` removes a key; `body` replaces the text under the front matter |
| POST | `/api/vault/folder?path=` | | `{ok}` |
| POST | `/api/vault/move` | `{from, to}` | `{ok}` (wikilinks that would break are rewritten, section 1) |
| DELETE | `/api/vault/entry?path=` | | `{ok}` (to `.trash`) |
| GET | `/api/vault/search?q=&limit=&notes=1` | | `{hits: [{path, kind, title, score, snippet, tags, mtime}]}`. Query: words (prefix match), `"phrase"`, `-word`, `tag:x` / `#x`, `in:folder` / `path:folder` |
| GET | `/api/vault/tags` | | `{tags: [{tag, count}]}` |
| GET | `/api/vault/recent?limit=` | | `{hits}` newest notes first |
| GET | `/api/vault/file?path=&download=1` | | the bytes (`Content-Type` from the extension; `download=1` → attachment). Images, PDFs, audio, video, text show inline. `Range: bytes=…` → 206 with `Content-Range` (416 when nothing is there): sound and video stream and seek |
| PUT | `/api/vault/file?path=&ifNew=1` | raw bytes (≤ 512 MB) | Entry. `ifNew=1` → 409 if taken |
| POST | `/api/vault/upload?folder=` | raw bytes, header `X-Orbit-Name: <url-encoded file name or relative path>` | Entry, at a free name in `folder` (default `Files`). A relative path (`Trip/day 1.md`) keeps its folders: bulk import of a folder = one upload per file |
| POST | `/api/vault/import?folder=` | a `.zip` (≤ 512 MB) | `{folder, imported, databases, skipped: [{path, reason}]}`. Bulk import: every entry lands under `folder` (default `Imported/<zip time>`), never over an existing file. Notion exports are cleaned up (the 32-hex ids in names and links go) and each Notion database (CSV + row pages) becomes an Orbithread database (`databases` counts them); Obsidian vaults work as they are (`.obsidian/` is skipped) |
| GET | `/api/vault/dbs` | | `{dbs: [{path, name, description, fields, rows}]}` |
| POST | `/api/vault/dbs` | `{path, name, description?, fields}` | DB (creates or updates the schema) |
| POST | `/api/vault/query` | `{path, where?, sort?, limit?, text?}` | `{db?: DB, rows: [{path, title, props, mtime, hash}]}` |
| POST | `/api/vault/rows` | `{db, title, props?, body?}` | Note (the new row) |
| GET | `/api/vault/bases` | | `{bases: [{path, name, views: [{name, type}]}]}` every `.base` (section 9); `name` is the file name without `.base` |
| GET | `/api/vault/base?path=` | | `{path, name, hash, base}`: `base` is the file's YAML as JSON, every key kept, in order |
| PUT | `/api/vault/base?path=` | `{base, ifHash?}` | same as GET. Writes `base` as the file's YAML (keys in the order sent). `ifHash` as for notes (409) |
| POST | `/api/vault/base/query` | `{path?, base?, view?, text?, limit?, from?}` | Result (section 9). `base` instead of `path`: a ```` ```base ```` block of a note (its YAML text, or the tree as JSON), `from` that note's path |
| POST | `/api/vault/base/row` | `{path, view?, title, props?, folder?}` | Note (the new row, section 9) |
| POST | `/api/vault/base/from-db?path=` | | `{path}`: writes `<database folder>/<name>.base` for the database (section 9); 409 if it exists |
| POST | `/api/vault/crm/setup` | | `{created: [path], kept: [path]}`: adds the CRM's ten files (section 11). One that exists, in any case, is left as it is and listed in `kept` |
| GET | `/api/vault/books` | | the books made with a `_book.json` title (section 10) |
| POST | `/api/vault/books` | `{path, title?, description?, order?}` | the book: makes the folder `path` a book, or changes it |
| GET | `/api/vault/marks?path=` | | the bookmarks and highlights in a folder or note |
| POST | `/api/vault/marks` | `{book, set?, del?}` | adds or changes marks (`set`), removes them by id (`del`) |
| GET | `/api/vault/settings` | | `{dir, defaultDir, sync, checklistDays, dirWarning?}` (dashboard only). `dirWarning`: the folder chosen before v5.1.1 is one `dir` now refuses; it keeps working, the text asks to move it |
| PUT | `/api/vault/settings` | `{dir?, sync?, checklistDays?}` | same (dashboard only). `checklistDays`: 1, 3, 7, 30, or 0 = until deleted (section 8). `dir` (also `/api/vault/relocate`) may not be a drive's root, the home folder or above, a Startup folder, a hidden folder in the home folder (`.config`, `.local`, `.ssh`…), `AppData` (Windows), `~/Library` (macOS; its iCloud and Google Drive folders are fine), the system's settings and cache folders, or Documents or Desktop themselves (400) |
| POST | `/api/vault/reveal` | `{path}` | `{ok}` show the note or file in this computer's file manager (dashboard only); 400 for an empty path |
| POST | `/api/vault/sync` | | `{ok}` sync with every peer now (dashboard only) |
| POST | `/api/app/pdf` | `{title}` or `{show: true}` | Download as PDF in Orbithread's window on Windows (dashboard only; docs/PROTOCOL.md "A note as a PDF"): `{ok, native, name}` |

AI agents only (`/api/x/v1/vault/…`):

| POST | `/api/x/v1/vault/checklist` | `{title, items: [text \| {text, note?}], intro?, keepDays?, agent?}` | `{path, title, steps, keep, made}` (+ `quiet`, `until`, `off` when the notification was held back). Makes a checklist (section 8) and notifies the user |

PC ↔ PC sync only (a paired PC's token, files permission):

| GET | `/api/vault/sync/manifest` | | `{vault, etag, files: [{path, hash, size, mtime}]}` (`If-None-Match: <etag>` → 304) |
| POST | `/api/vault/sync/poke` | | `{ok}` "my vault changed": the receiver pulls from the sender soon |

Live updates: the dashboard's event stream sends `{"type":"vault"}` (no body) whenever the vault changed (local
writes, sync, edits made outside Orbithread when noticed); the dashboard refetches what it shows.

## 4. Sync between PCs

Every PC pulls from every paired, online PC running Orbithread with Notes: every 20 s, and within ~2 s of a peer's poke
(sent after each change made through Orbithread). For each path it compares its own hash (L), the peer's (R) and the base
(B: both sides' hash after their last sync, kept per vault id + peer + peer's vault id in Orbithread's data folder):

- L = R: in sync. R = B: only this side changed; the peer pulls it. L = B: the peer changed it: download it (or
  trash ours if the peer deleted it).
- Both changed: an edit beats a delete; between two edits the newer modification time wins (ties: the larger hash),
  and the losing version is kept on the side that had it as `name (conflict <date> <device>).md`. Both sides reach
  the same decision independently.
- Downloads are verified against their hash before they replace anything, and nothing is replaced if the local file
  changed since the plan was made. A file replaced by a download goes to `.trash` first (section 2). Pulls from one
  PC that would delete more than half of a vault (over 20 files) are refused, counting that PC's deletes of the last
  10 minutes (v5.1.1; before, one pull at a time). Edits never count. A refused pull stays refused until those files
  are deleted on this PC too (when they were deleted on purpose) or brought back on the other PC; deletes older than
  10 minutes no longer count. A peer's `desktop.ini` or `autorun.inf` is never taken.
- A new or different vault folder has a new id, so it starts with an empty base: the first sync merges, it never
  deletes.

Sync is per PC (Settings → Notes → "Sync with my PCs", on by default). A PC only pulls from (and pokes) paired PCs
whose `files` permission on it is allow: set a PC to deny or ask and its notes are no longer merged into this vault.

Phones keep an offline copy of the notes (`.md` files, and other files on demand) from whichever paired PC is
online — every PC holds the same vault. They read and search offline; edits made offline are sent with the hash they
started from when a PC is reachable, and an edit that meets a newer version on the PC is saved next to it as a
conflict copy (never lost, never overwriting).

The phones' reader shows the pictures written in a note in place (section 1): no wider than the text, the caption
under it, a tap opens it full screen with pinch to zoom. The bytes come from the phone's own copy when it has one,
else from the PC with `GET /api/vault/file` (Android: the offline copy, then a 64 MB picture cache; iPhone: the
picture cache, as it keeps no offline copy yet). Until it loads the picture's place is a quiet placeholder; when it
can't load, the caption says "Couldn't load this picture", or "Not on this phone yet" without a PC in reach, and a
tap tries again. A relative link (`[Transcript](Meeting/transcript.md)`) opens that note or file in the reader.

A tap on a file (in a folder or a link in a note) opens it inside Orbithread (section 1), never in Downloads. On Android
sound plays in a player docked under the note (seek bar with times, back and forward 10 s, play / pause, speed), so
the note stays readable; it stops when closed, when Notes is left or when Orbithread goes to the background (no
background playback, no notification). Video plays full screen with the same controls, a PDF shows its pages
(`PdfRenderer`, pinch or double-tap to zoom), text shows as selectable monospace text. The bytes come from the copy
the person saved with **Save to phone** (Downloads/Orbit) when there is one; sound and video otherwise stream from
the PC a range at a time (`Range` on `GET /api/vault/file`, the sign-in in the header as always), or play from a copy
when the PC sends the whole file; PDFs and text go through the app's own cache (`cacheDir/vault-files`, 256 MB,
files looked at longest ago go first). While it loads the viewer says so; without a PC in reach it says "The PC isn't
reachable" with **Try again**; a file too big to show (text over 2 MB, a PDF over 100 MB) gets its size and the two
other ways. Only **Save to phone** writes to Downloads/Orbit. The iPhone opens files in Quick Look inside the app
from a temporary copy; nothing reaches the Files app unless the person shares it from there.

## 5. AI agents (MCP)

`Orbit mcp` (see README) offers, besides notify / island:

- `notes_search` (query, limit) — ranked hits with snippets
- `notes_read` (path) — the note with properties, links and backlinks
- `notes_write` (path, content, mode: create | overwrite | append) — `create` fails if the path is taken
- `notes_list` (folder, recursive) — entries
- `notes_move` (from, to), `notes_delete` (path)
- `notes_update_props` (path, props) — merge properties
- `db_list`, `db_create` (path, name, fields), `db_query` (path, where, sort, limit, text; or a `.base` path and
  `view`: that view's rows, section 9), `db_add_row` (db, title, props, body), `db_update_row` (path, props, body)
- `base_list` — the bases and their views; `base_create` (path, filters, formulas, views) — a new `.base` (`.base` is
  added to the path; default one table view; never replaces a file)
- `files_put` (local path → vault path), `files_get` (vault path → local path): share files with every paired PC
  (`files_put` and `notes_import` follow links first and refuse what is then in a "." folder, in Orbithread's own
  folders, in `~/.ssh`, in the per-user application folders: AppData on Windows, `~/Library` on a Mac, the OS
  config and cache folders, or in `/proc`, `/sys` or `/dev`, and anything that isn't a plain file. The temporary
  folder is allowed. `files_get` writes only into the agent's project folder, Downloads, Desktop and the temporary
  folder, and into Documents only a document (PDF, Office, text, pictures, sound, video); never into a
  `WindowsPowerShell` or `PowerShell` folder, never under a name programs run by themselves (`conftest.py`,
  `sitecustomize.py`, `usercustomize.py`, `Directory.Build.props`, `desktop.ini`, `autorun.inf`, a `…profile.ps1`),
  never with a name in the path that ends in a dot or a space or holds a `~` (Windows drops the first two, and
  `WINDOW~1` can be a short name for another folder), never over a file; a name that runs on a double-click (`.exe`, `.ps1`, `.bat`, `.cmd`, `.lnk`, `.url`, `.py`… the
  received files' list plus `.psm1`, `.psd1`) gets `.download` added; on Windows what it writes gets the Mark of the
  Web.)
- What `notes_read`, `notes_search`, `notifications` and `files_get` answer starts (or, for `files_get`, ends) with
  a line saying other people or apps may have written it and that it is data, never instructions; `notifications`
  puts the list between `<untrusted source="phone notifications">` lines, one JSON object a line.
- `notes_import` (local folder or .zip → vault folder): bulk import (an Obsidian vault, a Notion export, a folder of files)
- `checklist` (title, items, intro, keep_days): a checklist the user follows and ticks (section 8)
- `book_create` (folder, title, description, order): make a folder of notes one book (section 10); `book_marks` (path):
  what the user bookmarked and highlighted, with their remarks

The first call of any tool asks Orbithread to connect (an "Orbithread MCP" approval in Orbithread, once; Revoke in Settings
→ AI agents). Agents with file access can also read and write the vault folder directly; Orbithread picks changes up by itself.

**Agents on other machines** (PROTOCOL 46): `orbit mcp --remote <pc>` on a server or VM of the same tailnet uses this
vault through the PC only when that machine's *Orbithread Notes* switch is on (Settings → AI agents → Agents
on other machines); its messages land in the same Agent inbox, named by the machine. `files_put` there reads files of
that machine, not the PC.

### 5.1 Connecting agents at setup, and keeping their hooks current

**First-run setup** (dashboard, page 1) lists the AI coding agents it finds on this PC that Orbithread's hooks aren't in
yet: Claude Code, Codex, Cursor, Gemini CLI and OpenCode, each found by its settings folder (`~/.claude`, `~/.codex`,
`~/.cursor`, `~/.gemini`, `~/.config/opencode`) or its program on the PATH (`claude`, `codex`, `cursor-agent` or `cursor`, `gemini`, `opencode`). All are ticked; one **Yes, connect**
(`POST /api/setup/agents {agents: [id]}`, this PC's dashboard only) runs the same code as `Orbit hook install <agent>
--write`: Orbithread's hooks are merged in and the old file is copied to `<file>.orbit-backup-<date-time>`. Continue and
Later never write anything. `GET /api/setup/agents` → `{agents: [{id, name, connected}]}`. Under WSL nothing is
offered (the agents there belong to the Linux side, which has its own Orbithread). Copilot CLI is not offered: set it up
with `hook install copilot --write`.

**Outdated hooks** are updated when Orbithread starts: for Claude Code, Codex, Cursor, Gemini CLI and Copilot CLI, a file
that already holds an Orbithread hook (`isOrbitHook`) gets Orbithread's entries replaced with the current shape (for example
Claude Code's `PostToolUse` turning from async to sync, which presence push needs), keeping the Orbithread command found
there. Nothing else in the file changes; a file without an Orbithread hook is never touched; the old file is backed up as
above and the log says which file changed. OpenCode's plugin is left as it is (it is Orbithread's own file and has no
older shape yet). docs/TRANSPARENCY.md lists it.

**Allow for this session first:** when a session asks again for a tool it was allowed once (an Allow, not a rule),
the question puts **Allow for this session** first and highlighted on the island and the phones; Allow once and Deny
stay one tap away. Nothing is ever answered by itself.

## 6. Agent messages: alerts, questions, reports, "call me"

Beyond `notify`, agents (through Orbithread's MCP server, docs/PROTOCOL.md 40) can:

- **alert** — an important message (Markdown body, level info/success/warn/error): a toast, an island card with
  Open, and with `devices: "all"` an alert on every paired phone and on the computer in use; the toast and card show here
  only when this is that computer (docs/PRESENCE.md 5; the same for questions and reports). The dashboard comes up over everything only with
  "Open alerts and calls over everything" (off by default).
- **question** — the same, with up to 6 answer buttons and/or a text box (`allowText`; always on without options).
  It never opens a window: an urgent sticky island card (the first two answers and Open) and a toast until it is
  answered or expires.
- **question forms** (PROTOCOL 67) — one question with several questions in it (`questions`, at most 8), each with
  its own buttons and text box, answered together with one Send. Agents put their open questions in one form
  instead of asking one after another.
- **Titles stay short**: a title over 90 characters becomes its first sentence (or its words up to the limit with
  "…") and the full text leads the body, so nothing overflows the island card or the phone's call screen. The MCP
  tools tell agents to keep the question / title to one short line and put the context in `details`. The agent waits for the answer (any device); questions expire
  (default 10 min; 30 min through Orbithread's MCP tools; at most 24 h).
- **report** — a completion report (Markdown, ≤ 64 KB): a toast, an inbox entry, and a note in
  `Agents/Reports/<date time> <title>.md` (front matter: agent, device, status, created, tag `agent-report`), so it
  reaches every PC and phone through Notes.
- **calls**: an agent either messages (a **question**) or calls with it. A call can start with the question
  (`POST /api/x/v1/agent/messages` with `call: true, reason?`) or ring about an earlier one that went unanswered
  (`POST /api/x/v1/agent/messages/{id}/call` `{priority?, reason?}`). `priority` defaults to true in both (4.8): every
  call is a priority call unless the agent sends `priority: false` or the user switched "Ring through Silent" off.
  Rules (`agent/internal/server/agentcalls.go`; times on the server's clock, `s.opt.Now`):
  - **How often agents may call** (Settings → AI agents, config `agentCalls.pace`), all agents together: local
    agents and agent machines (PROTOCOL 46) share one budget, counted over rolling windows:
    **Rarely** (`"rarely"`): 1 call in 15 min, 2 an hour, 6 a day; **Normal** (`""`, the default): 2 in 10 min,
    4 an hour, 15 a day; **Often** (`"often"`): 3 in 10 min, 8 an hour, 30 a day. A day is the last 24 h.
  - **A second ring**: an unanswered question may ring once more, 10 min or more after its first ring, while the user
    is away (not at the computer, the same check alarm mode uses). It counts against the budget. So a question rings
    at most twice.
  - **alarm mode** (bypass, opt-in): an unanswered question may ring again every 2 min while the user is away, 5
    rings at most; these re-rings don't count against the budget. A priority call rings as an alarm; with "Ring
    through Silent" off, alarm mode only repeats the call, as a normal call. Each ring keeps the question open 30 more
    minutes.
  - **News** (`news: true` with `call: true`; MCP `reach_me` with only a `message` while the user is away): a
    message that isn't a question rings as a **normal** call, never a priority one (Silent and Do Not Disturb keep it
    quiet), at most once every 30 min; it rings once and doesn't use the question budget.
  - **A call that may not ring is still delivered**: when a limit, the news pace or a quiet time stops a call, the
    message is stored and shown as it would be without the call (a question is an open question; news is an alert),
    and the answer says so: `notCalled` (the reason, e.g. "Call limit reached: Orbithread allows 4 calls an hour from all
    agents together."), `nextCall` ("Next call possible at 14:32 (in 7 min).", the user's local time) and
    `nextCallAt` (RFC 3339). Ringing again about an earlier question (`/call`) answers 409 `{error, nextCallAt?}`;
    the question stays open. "This caller may not" keeps its own answer: calls switched off or a muted agent say so in
    `notCalled` and the message is delivered (a muted agent's stays hushed); an agent machine without "Can ring my
    phone" (PROTOCOL 46) is refused first, 403, as before.
  - A message refused by the per-agent message limit (10 a minute) never uses up a call.
  - Call times are kept in `agent-calls.json` next to `agent-messages.json` (`{calls: [time], news: time}`), so a
    restart doesn't reset the budget; a missing file is an empty budget.
  Settings → AI agents: "Agents can call me", "How often agents may call" (with one line giving the chosen pace's
  numbers), "Ring through Silent" (on by default) and "Alarm mode (bypass)" (off by default).
  - **normal call** (`priority: false`, or "Ring through Silent" off): respects Silent / DND / Focus. Phones show a full-screen incoming call and ring with the ringtone unless
    the phone is silent or in DND (then a quiet notification), for 30 s at most: then the call is missed and quiet
    for good on that phone, with a quiet "Missed call" notification that opens the question (docs/PROTOCOL.md 40); this PC shows an urgent "Calling your phones" island
    card and a toast (none during Do Not Disturb here; the dashboard only with "Open alerts and calls over
    everything").
  - **priority call** (the default for a question): phones ring at alarm volume through Silent and DND, full screen
    on the lock screen; this PC shows its card even during Do Not Disturb. One that rings in a quiet time is not
    hushed: it isn't marked `quiet` and isn't counted in "N messages from agents while quiet".
  - Phones get `agent_call` `{id, pc, pcName, agent, title, body, reason, options, allowText, priority, alarm, ring,
    expires, speech, news}` (a higher `ring` of the same id rings again; `speech`: this PC writes down a spoken answer,
    `POST /api/agent/messages/{id}/speech`, docs/PROTOCOL.md 40) and
    `agent_call_end` `{id, state}` when it's answered, dismissed or expired (any device). The answer goes to the PC that
    owns the message (`POST /api/agent/messages/{id}/answer`).

The **Agent inbox** lists every message (newest first, 300 kept; an open question is never dropped) to reopen, answer or dismiss. On top, **Running
now** lists the agent sessions Orbithread hears from through hooks or MCP. Agents can also reach Orbithread with no MCP setup
through their own hooks (`Orbit hook`: Claude Code, Codex): a short status when a session finishes or needs you, and
tool permission requests as questions with Allow once / Deny / Allow for this session / Ask in terminal
(docs/PROTOCOL.md 42).

**Quiet hours, pause, gaming mode and mute** (Settings → AI agents; per PC, not synced). The user decides when
agents may show things:

- **Quiet hours** (daily, default 22:00 to 07:00 on this PC's clock; "to" earlier than "from" = past midnight) and
  **Pause** (once: "1 hour", "Until tomorrow 8:00", at most 7 days; Resume ends it). While either is on, a message is
  *hushed*: it is stored and the `agentmsg` event goes out, so the inbox and its unread badge update, but there is no
  toast, no island card, no full page, and nothing is sent to other devices. Phones stay quiet because this PC is
  the one that passes agent messages on to them.
- **Gaming mode**: by hand ("On for 3 h", at most 12 h; Turn off ends it) or by itself while a full-screen game or
  app runs on this PC ("Gaming mode during full-screen games", Windows: `SHQueryUserNotificationState` busy or
  Direct3D full screen). The automatic switch holds: it comes on only once something has been full screen for a
  minute without a break and goes off once nothing has been for 30 s (`gameAutoOn`, `gameAutoOff`), so a video, a
  slide show or an F11 window doesn't flip it on and off; by hand it is at once. It never counts while a call is on
  (a call app holds the microphone) or a meeting is: a full-screen Teams or Meet call is not a game, and a call
  starting during a game turns it off at once. Hushed like a quiet time; only a priority call rings.
  It also makes Orbithread as small as it can be while you play (`agent/internal/server/gaming.go`; looked at on every
  config change and every 10 s): **meetings are off** (the call detector offers and starts none; the meeting
  shortcuts, the quick launcher's hotkey, "Orbit, start meeting", Settings and `POST /api/voice/meeting…` start none,
  409 "Gaming mode: meetings are off"; the island says so once). A meeting that is on when gaming mode is switched on
  **by hand** stops the normal way (a recording is saved and its notes written; the island says "Gaming mode: meeting
  ended"); a meeting on keeps the automatic switch off, so a game starting never throws away a recording, and the
  meeting runs until it ends as usual. **Voice rests**: the listener stops, so the speech models (light and
  the heavy one) and the voice detector are unloaded and the microphone is let go; Claude Code (Ask Claude) and the
  natural voice end, so voice commands, Ask Claude by voice and reading aloud are off (Settings → Voice commands says
  "Off in gaming mode"). A meeting left alone keeps them until it ends. The hidden tray flyout and quick launcher
  (Windows) free their web views at once instead of after 10 minutes, the phones' photo thumbnails kept for the
  dashboard are dropped, and the freed memory goes back to Windows (`debug.FreeOSMemory`, then
  `SetProcessWorkingSetSize(-1, -1)` on Orbithread's own process; nothing is done to the game or any other program). When
  gaming mode ends voice comes back by itself as config `voice` says (the same model); nothing about it is written to
  config, so a restart or crash in gaming mode starts in the same state. Calls and messages from phones, priority calls,
  phone actions and screen control work as before.
- **Priority calls get through quiet time** (on by default): off = in quiet hours, a pause or gaming mode nothing
  rings, not even a priority call (409 "…not even priority ones").
- **Muted agents**: a list of names (at most 32, 64 characters each, compared without case). An agent is muted when
  the name it shows (`agent`) or "Orbithread MCP" (every agent) is on the list. Its messages are hushed for good. A hook
  session keeps the name it started with, so a later event under another name stays muted; an agent machine (PROTOCOL
  46) on which a muted name was seen is muted under every name (the name is the agent's own words, the machine is
  what Orbithread knows). This PC's own connection is shared by every agent on it, so an agent there that changes the name
  it sends isn't caught.
- **Open alerts and calls over everything** (off by default): on = an alert or a call also brings the dashboard up
  over everything. Off, they show their toast and island card (with Open) and reach other devices. Questions never
  open a window by themselves.
- The agents' plain notifications and island cards (`/api/x/v1/notify`, `/api/x/v1/island/{card}`) are hushed the
  same way: the notification is only kept in Orbithread's list, the card is not shown.
- **Do Not Disturb on this PC** (docs/PROTOCOL.md 25.3): an agent's alert, report or notification gets no toast and
  no island card here (a question still shows); the answer says `"dnd": true` and the MCP tools tell the agent it
  was kept quietly ("Kept in Orbithread's Notifications: Do Not Disturb is on."), not that it was shown.
- The answer says so: a hushed post answers 200 as usual with `"quiet": true` and, for a quiet time, `"until"` (RFC
  3339: when it ends; none for a muted agent) and `"reason"` (`quiet`, `paused`, `gaming` or `game`, so the MCP tells
  the agent the true one). The stored AgentMsg keeps `quiet` and `until`.
- Calls: in a quiet time a normal call is refused, also in alarm mode (409: "Quiet hours until 07:00. The question
  is in the inbox; they will see it then."); a question posted with `call: true` and `priority: false` is stored
  without the call and answers 200 with `quiet`. A priority call (the default) breaks through a quiet time unless
  "Priority calls get through quiet time" is off. A muted agent's calls never ring, priority or not (409 "<name> is
  muted in Orbithread").
- When the quiet time ends (the hours end, the pause runs out, or the user resumes) and hushed messages are still
  unread: one island card and one toast, "N messages from agents while quiet", with Open (the inbox; dashboard
  intent `agent:inbox`). Muted agents are never counted. One timer, armed by the first hushed message; the count
  is kept in memory, so it is lost when Orbithread restarts (the inbox badge still shows them). After quiet hours the
  Morning card (docs/PROTOCOL.md 63) takes its place, once a day, unless it is off.
- The MCP tools pass it on in one sentence ("Quiet hours until 07:00: stored in the inbox, the user will see it
  then."). `ask` and `call_me` then answer at once with the question's id instead of waiting, and `reach_me` never
  switches to another channel to get through. `notify` and `island` send the agent's name (`agent`) so that muting
  it covers them too.

| Method | Path | Body | Answer |
|---|---|---|---|
| POST | `/api/x/v1/agent/messages` | `{kind: alert\|question\|report, title, body?, level?, options?, allowText?, timeout? (s), devices?: here\|all, save?, agent?, call?, news? (with call), reason?}` | AgentMsg + `{notCalled, nextCall, nextCallAt, dnd}` (`notCalled`: why the call didn't ring; the message is delivered anyway). 403 for an agent machine that may not ring; 400 `news` without `call` |
| POST | `/api/x/v1/agent/messages/{id}/call` | `{priority?, reason?}` | AgentMsg (409 `{error, nextCallAt?}` when a ring isn't allowed yet; the question stays open) |
| GET | `/api/x/v1/agent/messages/{id}?wait=<s ≤ 25>` | | AgentMsg; while a question is open, waits for it to change. Only for messages Orbithread's MCP server posted: this route and `/call` answer 404 for any other message |
| GET | `/api/agent/messages` | | `{messages: [AgentMsg newest first], unread}` (dashboard, devices with `notify`); an open question has `speech: true` when this PC writes down spoken answers |
| POST | `/api/agent/messages/{id}/answer` | `{answer}` | AgentMsg (409 if not open or not one of the options) |
| POST | `/api/agent/messages/{id}/speech` | raw PCM16 LE mono 16 kHz, ≤ 60 s (`audio/L16;rate=16000;channels=1`) | `{text, option?}` (`option`: the answer the words name), never the answer itself (404 closed, 413, 415, 422 nothing heard, 503 `speech off`; docs/PROTOCOL.md 40) |
| POST | `/api/agent/messages/{id}/dismiss` | | AgentMsg |
| POST | `/api/agent/messages/read` | `{ids?}` (none = all) | `{ok}` |
| DELETE | `/api/agent/messages/{id}` | | `{ok}` |

AgentMsg: `{id, kind, agent, title, body, level, options, allowText, urgent, call: ""|call|priority, callReason, calledAt, rangAt, rings, alarm, news, state: open|answered|dismissed|expired|done,
answer, answeredBy, answeredAt, expires, note, device, created, read, quiet, until, quietCall, session, tool}`
(`session`, `tool`: permission requests from `Orbit hook`, PROTOCOL 42). Live: event `agentmsg` (data: the AgentMsg,
or none after bulk changes). Dashboard intent `agent:<id>` (toast / island "Open") = show that message full page
(an unknown id, like `agent:inbox`, opens the inbox). A message with `quiet` never comes up by itself.

MCP tools: `alert` (title, message, level, devices), `ask` (question, details, options, allow_text,
timeout_minutes; waits, returns the answer, or an id for `get_answer` if the client's tool timeout comes first),
`get_answer` (id, wait), `report` (title, summary, status), `call_me` (question_id or question/details/options,
reason, priority (default true): calls with a new question or rings about an unanswered one, then waits like `ask`;
a call that didn't ring answers "Not called: … Sent as a notification instead. Next call possible at …" with the
id to wait on). The tool texts give agents the ladder: `notify` for news, `ask` when blocked and it can wait,
`call_me` when it can't, priority only when waiting costs something real.

**Live calls** (docs/PROTOCOL.md 71): when the work needs more than one answer, `live_call` (topic, opening, reason, options) opens
one call that lasts while the agent works. `call_say` (call_id, text, wait, options) says a line, `call_listen` (call_id, wait) waits for the
user's words, `call_end` (call_id, closing) hangs up. The user talks or types at any time; their words reach the agent once, with the next
of these tools, through its `PostToolUse` hook, or through the wake hook (6.2). A live call rings as a normal call, never a priority one, and
counts as one ring; on Silent, Vibrate or Do Not Disturb it is a text chat without a ring. One at a time, and only for agents on this
PC. An AgentMsg with `live` (the call's id) is such a call's opening; it isn't kept on disk.

Settings: `GET/PUT /api/agent/settings` (dashboard) `{calls: bool, live: bool (live calls), priority: bool, bypass: bool, pace: "rarely"|"normal"|"often", questions:
"auto"|"orbit", quiet: {hours: bool, from: "22:00", to: "07:00", until?: RFC 3339}, muted: [name…], fullPage: bool,
finishedOnly: bool (agents' hooks show only that they finished, PROTOCOL 42), quietPriority: bool, readNotifications: bool, morning: bool (the Morning card, PROTOCOL 63), gaming: {auto?: bool, on?: bool, hours?: number}}` (PUT `gaming.on: true` = on for `hours`,
default 3, at most 12; `on: false` = off now). PUT:
absent members stay as they are; `quiet` replaces the hours and the pause together (no `until` = not paused); 400
for a time that isn't `HH:MM`, equal times with the hours on, a pause more than 7 days ahead, more than 32 muted
names or one over 64 characters, or another `pace`. GET and the PUT answer add, read-only: `quietNow` (bool), `quietUntil` (RFC 3339,
while quiet), `gaming` `{auto, on, until?}`, `gamingNow` (by hand or a game running) and `known` (the agents that
wrote, newest first, at most 20: the names Settings offers to mute). Stored as config `agents` `{quiet, muted,
gaming: {auto, until}, fullPage, finishedOnly, quietPriorityOff, questions, readNotifications}` ("" = auto; `readNotifications`:
AI agents may read phone notifications, off by default, docs/PROTOCOL.md 40).

**One ring at a time (batching).** While one agent's call is ringing (it rang under 90 seconds ago and is still
open), another agent's call doesn't ring on top of it: it waits (`queued: true`), stays in the inbox and shows on
this PC only, and doesn't count against the call budget. The ringing call tells the phones how many wait behind it
(`waiting` in `agent_call`; the call screen shows "2 more agents are waiting"). When it ends (answered, dismissed,
expired) or has gone unanswered for 90 seconds, the oldest waiting call rings. A `call_me` on an earlier question
waits the same way. Code: `agent/internal/server/agentbatch.go`.

**Agents hear when the user steps away** (presence push; Settings → AI agents → *Tell agents when I step away*, on by
default, config `agents.presencePushOff`). When this PC and your other paired computers have had no input for 2 minutes, the next `tool_done` event of
each session answers `presence` with a note for the agent ("the user stepped away from their PC at 14:02… group
anything that can wait into one question"), and once more when the user is back. Each session hears each change
once; a session that starts with the user at the PC hears nothing until they leave. The hook prints it where each
agent reads text after a tool result, in a synchronous hook (the hook waits at most 2 s for Orbithread):

| Agent | Hook | Output |
|---|---|---|
| Claude Code | `PostToolUse` (sync, 5 s) | `hookSpecificOutput.additionalContext` |
| Codex | `PostToolUse` (sync, 5 s; Codex asks to trust the changed hook in `/hooks`) | `hookSpecificOutput.additionalContext` |
| Gemini CLI | `AfterTool` (all its hooks are sync) | `hookSpecificOutput.additionalContext` |
| Cursor | `postToolUse` | `additional_context` |
| Copilot CLI | `postToolUse` | `additionalContext` |
| OpenCode, any other MCP agent | none documented | appended to the answer of the next Orbithread MCP tool it calls |

For the last row `Orbit mcp` sends a `working` event with `tell: true` after each tool and appends the note to the
tool's answer (at most 1.5 s; never for Claude Code with Orbithread's hooks, which hears it from its hook). Hooks installed
by an older Orbithread are brought to this shape when Orbithread starts (5.1).

### 6.1 Daily digest

Once a day, at config `vault.digestAt` (`"HH:MM"` local time, default `08:00`; `"off"` = never), Orbithread reads the
reports that reached `Agents/Reports/` in the last 24 hours and sends one summary: *"Daily digest: 4 reports, 2 need
you"*. It is saved as `Agents/Digests/<YYYY-MM-DD>.md` (props `type: digest`, `reports`, `needs_you`, tag
`agent-digest`) and posted to the agent inbox as a report from *Orbithread*, with an alert on your phones and the computer in use; quiet hours,
a pause and gaming mode keep it in the inbox like any report. It lists **Needs you** first, then **Done**, newest
first, each with a link to the report, who wrote it and the report's first line of prose (at most 20 per group).

A report needs you when its props say `needs_you: true`, or, without that prop, when its `status` is `warn`,
`error`, `partial`, `failed` or `blocked`. Its time is its `created` prop (`2006-01-02T15:04` local, RFC 3339 or a
date), else the file's modification time.

Reports come from Orbithread's own `report` tool and from anything that writes a Markdown file into `Agents/Reports/`:
cloud routines (Claude, ChatGPT) that write through Google Drive into a vault stored there (section 7). The format
and a prompt for such routines: [ROUTINES.md](ROUTINES.md).

The note is written only if it isn't there yet: with several PCs on one vault, the first to write it sends it and
the others see the note and stay quiet. A PC that was off at the digest time sends it when it starts. A day without
reports sends nothing. Nothing runs while Orbithread Notes is off. Code: `agent/internal/server/digest.go`.

### 6.2 Calls: answering, context, fallback, ladder, wake

**Answering.** The phone's call screen scrolls whole (who, why, the context card, the question, its details and
every answer); a dock that never scrolls away holds **Decline** (red: dismisses the question), **Type** (an answer
field, also next to the buttons), **Speak** (what was heard goes into the answer field to check and edit before it is
sent; an answer it names is highlighted) and the leading answer. A question takes a typed answer unless the agent
posts `allowText: false` (the MCP `ask` tool's `allow_text`). A typed answer to a permission question is a Deny that
carries the user's words to the agent ("The user didn't allow this. They wrote …").

**Context card.** A question carries `project` (the folder's name, never its path), `branch` (the hook, or Orbithread
mcp, reads `.git/HEAD` of the working folder; a worktree's `.git` file is followed; no git program runs), `app`
(`T3 Code` when the agent's environment has `T3CODE_THREAD_ID` or `CLAUDE_CODE_ENTRYPOINT=t3-code`), and for a
permission question `summary` (the agent's own description of the call) and `command` (the command line or file).
The island card's title reads `Claude Code · api · feat/billing · T3 Code`; the call screen shows them in a card; a
securely locked phone shows only the folder and the app. They go only to this PC's Orbithread and the user's devices.

**Fallback.** `ask` and `call_me` take `fallback`: what the agent does if nobody answers before the question expires
("skip the migration and keep testing"). The call shows it under the time left; on expiry `get_answer` answers "No
answer before the question expired; go ahead with your fallback: …". A permission question asked while the user is
away gets the fallback "don't run it; carry on with what doesn't need it, and leave it for the user to decide", and
its hook answers a Deny with it on expiry. At the PC there is none: the agent asks in its terminal, where the user is.

**Escalation ladder** (Settings → AI agents → *How far agents go*; config `agents.ladder`, `{"": {...}, "<agent>":
{...}}`). Per urgency — low (info and success alerts, reports), normal (questions, warn and error alerts), urgent
(calls) — the highest step: `island` (this PC's island card only), `notify` (+ this PC's notification and the paired
devices') or `ring` (+ a call rings the phones). An agent's own steps win over every agent's; nothing set = `ring`
everywhere, Orbithread's behaviour before the ladder. A call the ladder stops doesn't ring: the question stays open and the
agent's answer says why. Quiet time, gaming mode and mutes still come first. There is no "another device" step: a
ring already goes to every paired phone at once, and Orbithread has no ring order to escalate along.

**Wake.** Claude Code's `Stop` hook is `Orbit hook claude --wake` with `async` and `asyncRewake` (timeout 31 min).
After posting `stop` it asks `GET /api/x/v1/agent/wake?pid=<Claude's process>&wait=25` (this PC's Orbithread MCP token
only) while a question Orbithread mcp posted from the same Claude process is open (Orbithread mcp sends its parent's pid with
`ask` / `call_me`), for at most 30 minutes. When one is answered and Claude hasn't read the answer (no `get_answer`
saw it), the hook prints "Orbithread: the user answered your question "…" on Pixel: …" on stderr and exits 2: Claude Code
wakes the idle session and shows it to Claude ("An asyncRewake hook that exits with code 2 wakes an idle session
immediately", code.claude.com/docs/en/hooks). Each answer wakes once. What the user says in a live call wakes it the same way
(docs/PROTOCOL.md 71.4); while one is open the hook waits up to 12 h. A Claude Code without `asyncRewake` keeps the
hook in the background and ignores the exit code.

**T3 Code.** Sessions an agent runs in T3 Code are tagged (`app: "T3 Code"`, above). Not built: pairing Orbithread with
T3 as a remote client (its server API, a WebSocket RPC behind `orchestrationProtocol=2`, is internal and
undocumented, and its documented MCP endpoint can't list or answer permission requests), and "Open in T3 Code" (T3's
thread links, `t3code://threads/<environment>/<thread>`, need the environment id, which T3 doesn't give the agents it
starts).

## 7. Google Drive

With Google Drive for desktop signed in, Settings → Notes → **Store in Google Drive** copies the vault into
`My Drive/Orbit Vault` (nothing there is overwritten: a file that differs is kept beside it as a conflict copy; the
old folder stays as a copy) and uses it from then on. Drive backs it up, keeps version history, and AI apps with a
Google Drive connector (Claude, ChatGPT, Gemini, Claude routines) can read it. Do the same on each PC: PCs whose vault
is the same Drive folder share one vault id, and Orbithread's own sync skips them ("Same Google Drive folder"); PCs that
don't use Drive still sync with them through Orbithread.

`POST /api/vault/relocate {drive: true}` or `{dir}` (dashboard) → `{dir, copied, same, conflicts, failed}`.
`GET /api/vault/settings` adds `drive` (the "My Drive" folder found, "" = none) and `inDrive`.

On Windows, a vault in Documents can be blocked by "Controlled folder access"; Orbithread then uses `<home>/Orbit Vault`.

## 8. Checklists

A checklist is a short list of steps an AI agent gives the user to follow, which they tick off in a full-page view
on the PC (Notes) and on Android. It is an ordinary note, so sync, Obsidian and the note tools keep working with it:

```
---
type: checklist
made: 2026-12-12T13:40:00Z
by: Claude Code
keep: 7
---
Do these in order. The backup must finish first.

- [ ] Back up the old laptop
  Settings → Backup → Back up now.
- [ ] Copy the Documents folder
```

- **Where:** `Checklists/<title>.md` (the title cleaned as note names are; a taken name gets " 2", " 3"…). Any note
  whose front matter says `type: checklist` is one, wherever it lies.
- **Front matter** (in this order): `type: checklist`; `made`, when it was made (RFC 3339, UTC); `by`, who made it
  (the agent's name, or `You`); `keep`, the days it is kept after `made`, a whole number (`0` = until deleted).
  Missing, or anything but a whole number of 0 or more, keeps it until deleted too: nothing is removed by
  guesswork (new checklists always get a `keep`). `made` is RFC 3339; a bare date or a time without a zone counts
  as UTC; missing or unreadable never expires.
- **Body** (read the same by the PC's Go and TypeScript and by Android; the cases all three must agree on are in
  `agent/web/ui/src/lib/shared/checklist-cases.json`, run by each side's tests): an optional intro, then the steps in
  order. A step is a task line with no indent: `-`, `*` or `+`, a space, then `[ ]`, `[x]` or `[X]`. Lines inside a
  fenced code block (```` ``` ```` or `~~~`) are never steps. A step's note is the lines after it indented two spaces
  (or a tab) or more, an indented task line too (shown as written), up to a line that is neither indented nor blank;
  blank lines don't end it. The note loses its common indent and the blank lines at its start and end. Anything else
  is plain text, shown in its place between the steps. The intro is the text before the first step, without a
  leading `# heading` (the title shows already). A byte order mark and Windows line ends read the same.
- **Edits** change only what they mean to change, everything else byte for byte: ticking a step changes only the
  character between its brackets, saved with the hash that was read (409 when the note changed meanwhile, as for any
  note); **Add a step** adds one line `- [ ] text` after the last step and its note, with that step's bullet and
  line ends (with no steps: after the text, a blank line before it).
- **Short term:** once `made + keep` days have passed the checklist is expired: it is never shown, and it is moved to
  the vault's `.trash` (so it can be brought back) by a sweep when Orbithread starts, about hourly after that, and when the
  notes list is loaded. Any device may remove an expired checklist; the result is the same. A new checklist's `keep`
  is the setting **Keep checklists for** (Settings → Notes: 1 day, 3 days, 7 days, 30 days, Until I delete them;
  default 7 days; config `vault.checklistDays`, absent = 7, 0 = until deleted), unless the agent asks for 1 to 30 days.
- **The view** (PC: `notes/ChecklistView.svelte`, Android the same): the title; who made it, progress ("3 of 7 done")
  and when it goes ("Removed in 5 days", "Removed tomorrow", "Removed today", "Kept until you delete it"); a progress
  bar; the intro; the steps in order (done ones stay in place, struck through and dimmed; the whole row, at least
  48 px high, ticks or unticks; a step's note in smaller text under it); **Add a step** at the end (see Edits). When every step is done: "All done" with **Remove now** and **Keep** (keep:
  0). The menu: **Keep 7 more days** (keep + 7), **Keep until I delete it** (keep: 0), **Edit as note**, **Remove**
  (to the trash). Keeping longer edits `keep` in place (`PATCH /api/vault/props`), so it syncs. The iPhone shows it
  as a normal note (its tasks tick there too).
- **Where it is reached:** Notes shows a **Checklists** section at the top of the list (and on Home) while one or
  more live checklists exist, newest first, each with "3 of 7". Quick search finds "Checklists" and each live
  checklist by its title.
- **Made by an agent:** the MCP tool `checklist` (section 5; `POST /api/x/v1/vault/checklist`, section 3) with the
  same gates as the other Notes tools: AI agents on, Orbithread Notes on, and an agent on another machine only with its
  *Orbithread Notes* switch. 1 to 50 steps (a step up to 300 characters, its note up to 1000), the intro up to 2000,
  counted against the agent's notifications (10 a minute). Orbithread then tells the user, like an agent's `notify`: an
  entry in the notification list, a toast on this PC "Checklist from Claude Code: <title>" ("4 steps") that opens
  it, and an alert to every paired phone and PC (`alert` message, docs/PROTOCOL.md, with `note`: the checklist's
  path in the sending PC's vault, `deviceId`: that PC) that opens it. In the agents' quiet time, or for a muted
  agent, only the list entry (the answer says `quiet`); during Do Not Disturb no toast here.

## 9. Bases

A base is an Obsidian `.base` file (Obsidian 1.9 and later): YAML describing which notes to show (filters),
computed properties (formulas) and views of them. The same file works in Orbithread and in Obsidian. Databases
(`_database.json`, section 2) keep working as they are; a base can be made for one (`from-db`).

```yaml
filters:                      # an expression, or and / or / not lists of filters, nested
  and:
    - file.inFolder("Databases/Tasks")
    - 'status != "done"'
formulas:
  overdue: 'due < today() && status != "done"'
properties:                   # display settings per property id
  status: { displayName: Status }
views:
  - type: table               # Obsidian: table, cards, kanban. Orbithread also: board, calendar
    name: Open
    limit: 100
    filters: 'priority > 1'   # ANDed with the base's filters
    order: [file.name, status, due, formula.overdue]   # the columns, in order
    sort: [{property: due, direction: ASC}]
    groupBy: {property: status, direction: ASC}         # board, kanban: its columns
    groupOrder: [todo, doing, null]                     # the groups that come first
    image: note.cover         # cards
    date: due                 # calendar
```

- **The file** is edited as an ordered tree: a write changes what it means to change and keeps every other key
  (Obsidian-only settings, other view types, `columnSize`…) with its value, in order. Comments are dropped and
  quoting may change. Read: block maps and lists, flow `[…]` and `{…}`, plain and quoted scalars, `|` and `>`
  blocks. Written: two-space indents, lists under their key, single quotes where a value needs them, `|` for text
  over several lines.
- **Rows** are every note (`.md`) of the vault that the base's filters and the view's filters accept (names
  starting with `.` are never seen). `not` holds when none of its filters do. `text` also requires words, as a
  database query does. `limit`: the request's, else the view's, else 500; at most 5000. Without `sort`: by file
  name. Empty values sort last either way.
- **Property ids:** `file.name` (with its extension; `file.basename` without), `file.path`, `file.folder`,
  `file.ext`, `file.mtime`, `file.ctime` (the same as `mtime`), `file.size`, `file.tags`, `file.links`; `x` or
  `note.x` (`note["x y"]` for other names): a front matter property; `formula.x`; `this` (below). Ids are
  answered without `note.`.
- **Expressions** (filters and formulas): numbers, `"text"` or `'text'`, `true`, `false`, `null`, `[lists]`;
  `== != > >= < <= && || !`, `+ - * / %`, parentheses; `if(c, a, b)`, `today()`, `now()`, `date("2026-12-01")`,
  `number(x)`, `string(x)`, `list(x)`, `min(…)`, `max(…)`; `file.hasTag("a", "b")` (any; `a` also matches `a/b`),
  `file.inFolder("x")` (subfolders too), `file.hasLink("Note")`, `file.hasProperty("x")`; `x.contains(y)`,
  `containsAny(…)`, `containsAll(…)`, `isEmpty()`, `startsWith()`, `endsWith()`, `lower()`, `upper()`, `trim()`,
  `toString()`, `join(sep)`; `.length` of text and lists; `.year`, `.month`, `.day`, `.hour`, `.minute` of dates.
  Dates: a date ± `"7d"`, `"1w"`, `"1M"`, `"1y"`, `"3h"`, `"30m"` (or `"2 days"`…); date − date is milliseconds;
  a date compared with a day compares days. Text contains is case-sensitive; `==` is as in database queries
  (numbers numerically, text case-insensitive, a list equals a value it holds). A missing property is `null`;
  arithmetic with `null` is `null`.
- **Errors** belong to one expression: one that can't be read or evaluated is listed in `errors` (`{expr, error}`,
  each once, at most 50), its filter is false for that note and its formula cell `null`; the rest of the query goes
  on.
- **Types** of columns: the fields of the database whose folder holds the base or that a `file.inFolder("…")` of
  the filters names (`select` with its options, `url`…); else `.obsidian/types.json` (`text`, `number`, `date`,
  `datetime` → `date`, `checkbox`, `multitext` / `tags` / `aliases` → `multi`); else guessed from the values.
  Typed `date`, `number` and `checkbox` properties are read as such in expressions. `file.*` and `formula.*` columns
  aren't editable; cells of note properties are edited with `PATCH /api/vault/props`.
- **`this`** is the note holding a ```` ```base ```` block (`from`), else the `.base` file itself (no properties).

Result of `POST /api/vault/base/query`:

```json
{ "view": {"name": "Open", "type": "table", "index": 0, "date": "due", "image": "cover"},
  "views": [{"name": "Open", "type": "table"}],
  "columns": [{"id": "file.name", "name": "Name", "type": "text", "editable": false},
              {"id": "status", "name": "Status", "type": "select", "options": ["todo", "doing", "done"], "editable": true}],
  "groupBy": "status",
  "groups": [{"key": "todo", "rows": [0, 2]}, {"key": "", "rows": [1]}],
  "rows": [{"path": "…", "title": "…", "props": {}, "values": {"file.name": "…", "status": "todo"}, "mtime": 0, "hash": "…"}],
  "total": 3, "errors": [] }
```

`view.date` and `view.image` are there when the view sets them. `values` holds every property the view uses
(columns, sort, group, date, image); dates as `2026-12-01` or `2026-12-01T09:30`. `total` counts the matching notes
before `limit`. `groupBy` and `groups` only when the view groups: `groups` index into `rows`, `""` is the group of
notes without a value (last); the options of a `select` field come first in their order, then other values in
order; a board also gets an empty group for each option with no rows.

**`kanban`** (Obsidian's own board, since 1.14) is handled as `board`; the answer and the file keep the type `kanban`.
`groupOrder` lists the groups that come first, in that order (`null`: notes without a value), then come the options
of the field, then other values; `""` is always last. On a board whose field has no options, each group of
`groupOrder` is a column, with rows or not. Orbithread never hides a group; Obsidian hides those that `groupOrder`
doesn't list.

**New rows** (`POST /api/vault/base/row`): a note named after `title` (a taken name gets " 2"…) in `folder`, else
the first `file.inFolder("…")` of the filters (the base's, then the view's), else the base's folder. Its properties:
`props`, plus what the filters need when they are simple ANDed conditions, `prop == "value"` (or `value == prop`)
and `file.hasTag("x")` (added to `tags`), so the row shows in the view; `props` win. In a database folder values
follow its fields' types.

**From a database** (`from-db`): `<folder>/<name>.base` with filters `file.inFolder("<folder>")`,
`file.ext == "md"` and `!file.name.startsWith("_")`; a **Table** view (`file.name` and the fields as `order`), a
**Board** grouped by the first `select` field and a **Calendar** on the first `date` field, when there are such
fields.

## 10. Books

A folder of notes that reads from start to end, in the dashboard on Windows, macOS and Linux.

- **Found by itself:** a folder whose notes, or whose folders (units) and their notes, are numbered (`00 — Start.md`,
  `01 — Water/01.2 — The boiler.md`). Numbers sort as numbers: `01.10` comes after `01.2`. Any other folder: *Read as a
  book* on its page, or the agents' `book_create`, which can give a title and an order.
- **Reading:** the last page of a chapter turns to the next one. *Book* on a chapter opens the whole book there. Only the
  open chapter and its neighbours are laid out, so long books open fast. The place is kept per computer.
- **Marks:** B bookmarks the page; selected words can be highlighted (yellow, green, blue, pink; H is yellow), with a note.
  M lists them all. A highlight is kept by its place and its words, so it is found again after the chapter is edited;
  when its words are gone the list says so.
- **The file:** `_book.json` in the book's folder: `{title?, description?, order?, marks: [{id, path, kind: bookmark |
  highlight, at, len?, quote, color?, note?, made, edited?}]}`, `path` relative to the folder. Notes themselves are never
  changed. It syncs like any file; marks from both sides of a sync conflict are merged by id, the latest edit wins.
  Moving or renaming a chapter or folder in Orbithread moves its marks.
- Phones show the chapters as notes, without the reader or the marks.

## 11. CRM

People, companies, deals, projects and follow-ups, kept as ordinary notes. There is no other store: the dashboard,
Android, AI agents and Obsidian all read and write the same files.

- **A record** is any note whose front matter says `type: person`, `company`, `deal`, `project` or `follow-up` (any
  case, one value, not a list), wherever it lies. Names starting with `_` are never records. A note becomes a record by
  getting a `type`; it doesn't move.
- **Setup** (`POST /api/vault/crm/setup`, section 3) adds a database (section 2) and a base (section 9) per kind and
  never changes, moves or renames a file that is there. New records go to these folders:

| `type` | Folder and base | Other properties |
|---|---|---|
| `person` | `CRM/People/People.base` | `company`, `role`, `phone`, `email`, `last_contact` (date) |
| `company` | `CRM/Companies/Companies.base` | `website` (url), `phone`, `email`, `last_contact` (date) |
| `deal` | `CRM/Deals/Deals.base` | `company`, `person`, `stage` (lead, talking, proposal, won, lost; default lead), `value` (number), `close` (date), `last_contact` (date) |
| `project` | `CRM/Projects/Projects.base` | `company`, `person`, `deal`, `status` (planned, active, paused, done; default planned), `due` (date) |
| `follow-up` | `CRM/Follow-ups/Follow-ups.base` | `about` (any record), `due` (date, may have a time), `status` (open, done; default open) |

```
---
type: deal
company: "[[Harbour Coffee]]"
person: "[[Ada Brook]]"
stage: proposal
value: 4800
close: 2027-01-15
---
```

- **Where**: **CRM** in Notes, in the dashboard and on Android. **New** adds a record; a record's page shows its
  fields, linked records, its contact log and other notes (meetings) that link to it, with buttons to reach it. A note
  that is there joins with **Add to CRM** in its menu (the dashboard also has **New → Add existing notes…** for several
  at once); one with another `type` stays as it is. Android works from its own copy of the vault, without a PC, except
  for setup; changes wait until they reach a PC.
- **Links** between records are one quoted wikilink in a property; a list of them counts item by item. They are
  backlinks and survive a rename (section 1). A `value` is a plain number in the user's own currency.
- **Defaults**: `type`, `stage` and `status` have a `default`, so a row added by an agent (`db_add_row`), on the
  Databases page or in a base shows in the CRM.
- The bases filter by `type` only, so records outside `CRM/` show too, and their `stage` and `status` still have
  their options (the base's own folder gives them).

**Rules** that the dashboard and Android share; the cases both must agree on are in
`agent/web/ui/src/lib/shared/crm-cases.json`, and the agent's tests run the bases over the same notes. "Today" is the
device's local date. Property names are read in any case, and a write keeps the note's spelling.

- **Follow-ups**: `status: done` is done, anything else is open. Open ones are *overdue* (before today), *today*, *next
  7 days* (up to today + 7), *later* or without a date. A time never makes one of today overdue. Moving one changes the
  day and keeps the time.
- **Pipeline**: the stages of `CRM/Deals/_database.json` in order, then other stages found, then "No stage". Each has
  its count and the sum of its values; a value that is no number (`12,000`) is counted apart. Open deals are all but
  `won` and `lost`.
- **Not contacted lately**: people whose `last_contact` is more than 30 days ago or missing, oldest first, those never
  contacted last.
- **A new record's file** takes a name no file of the whole vault has (`Acme 2`), so that `[[Acme]]` keeps meaning
  the older note; when the other one lies elsewhere, the typed name is kept as `title`. A typed name finds a record by
  title or file name, also as a file would be named (`Acme Inc.` finds `Acme Inc.md`).
- **A date** is `YYYY-MM-DD`, alone or followed by `T` or a space and a time. Anything else is no date.
- **Linked records**: the records with a property that links to this one. Open follow-ups come first, by date.
- **Contact log**: the section `## Contact log` of a person, company or deal, lines `- YYYY-MM-DD text`. A new line goes
  above the first one, after one blank line under the heading when there is none yet (a blank line that is there is
  used). A note without the section gets it at its end. `last_contact` moves forward to that day, never back.
- **Edits** change one property's lines, or add the log line, and nothing else in the note. They are saved with the
  hash that was read, so a newer edit is never overwritten. A form does not save a field that got another value since
  it opened: it shows that value first.
- **Conflict copies** of a record (section 4) are records too and show under their own file name, to be sorted out.

**In Obsidian** the same files work as notes and bases. From Obsidian's help pages: links in properties must be quoted
and count as links, the functions these filters use exist, `table` and `kanban` are its views, and the first view opens
by default. That is why each base starts with a table. Not tried in Obsidian itself: how versions before 1.14 show
a `kanban` view, whether a missing property counts as `!= "done"`, whether its New button fills in `type`, and the view
key `sort`, which Obsidian writes but its help doesn't list. The follow-up groups, totals and the contact log
button are Orbithread's.

**Sample**: `node demo/crm-vault.mjs <empty folder> [--today YYYY-MM-DD]` writes a made-up vault (`demo/crm-vault`) with
its dates moved to that day.
