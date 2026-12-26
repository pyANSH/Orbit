<!-- SPDX-License-Identifier: GPL-3.0-or-later -->

# Local extensions, proposed protocol v1

This implementation spec accompanies the [restoration plan](README.md). The examples use
invented IDs and content. All limits below are proposed defaults unless attributed to existing code.

## Site extensions for the first release

The registry starts empty. Import a local JSON file in **Settings > Island > Extensions**. Show
the action, exact HTTPS destination and every additional sign-in host before asking the user to
add it. The file contains data only. The host never fetches a manifest from a URL, starts code,
injects scripts or opens a page during installation.

An author can save the following example as `board.json`. Replace the reserved example domain
with a site the user trusts. The optional window size describes the compact viewport in points.

```json
{
  "version": 1,
  "id": "example.board",
  "name": "Board",
  "title": "Open board",
  "url": "https://board.example.org/projects",
  "loginHosts": ["accounts.example.org"],
  "window": {"width": 640, "height": 540}
}
```

- Limit the file to 16 KiB. Reject unknown fields and unsupported versions. An ID has 1 to 64
  lowercase ASCII letters or digits with optional dot or dash separators. Start with a letter.
  Require readable plain text for the name and title, at most 40 and 32 characters respectively.
- Accept an HTTPS address with a public hostname. Reject credentials, explicit ports, query strings,
  fragments, local names, IP literals and wildcard hosts. Up to four additional distinct sign-in
  hosts can receive top-level navigation. Show the current host in the window at all times.
- A custom viewport ranges from 320 to 1200 points wide and 280 to 960 high. Keep the window inside
  the usable display and allow expansion. A site cannot position itself or choose the window level.
- Adding a site enables its manual action. Reminders start off. Keep the registry, consent and
  schedule on the current Mac. Never mirror them to a paired device. WebKit owns website data.
  A second import with an existing ID must fail. To change a destination, remove it and approve
  the new file. Never reuse an earlier installation's pending click or site data.

Use the unlocked local dashboard session for every operation. Return installations under
`extensions` in a stable order. Use the opaque `instance` returned for each installation so a stale
dashboard cannot change a later installation of the same manifest. Settings writes cannot change a
manifest, set a new URL, supply an answer or edit previous delivery state.

| Local route | Effect |
| --- | --- |
| `GET /api/island/extensions` | List the installed manifests, enablement and schedules. |
| `POST /api/island/extensions` | Import one manifest after approval. Return the updated list. |
| `PUT /api/island/extensions/{instance}` | Replace enablement and schedule. Return the updated list. |
| `POST /api/island/extensions/{instance}/open` | Accept an empty object and launch the approved action. The reminder button runs the same action. |
| `DELETE /api/island/extensions/{instance}` | Revoke before clearing site data. Leave a disabled installation for retry if deletion fails. Return the updated list on success. |

The settings payload below keeps the manual action available. Permit 1 to 6 slots per day and
15 to 360 minutes between offers. See [Scheduling](#scheduling) and [Hosted sites](#hosted-sites).

```json
{
  "enabled": true,
  "schedule": {"enabled": false, "start": "09:00", "end": "18:00", "gapMinutes": 90, "limit": 3}
}
```

## Service extensions for later releases

The following installation and transport rules apply to a companion process that needs to compute
results, publish status or handle button clicks. The initial website implementation is independent.

### Installation and authority

1. **Turn on local services** on this device. Add `localServices.enabled` with an explicit false default
   and bind the new feature switch to that field. [Features without a getter](../../../agent/internal/server/features.go)
   normally default on. The old `extensions` feature ID [remains retired](../../../agent/internal/config/retired.go).
   Keep [migrateAgentLink](../../../agent/internal/config/config.go) unchanged. Neither an old grant nor an
   old switch authorizes a new process.
2. **Install and start a companion separately.** It owns updates, provider sign-in and any opt-in login
   item. Orbit neither launches the binary nor accepts a command line. An offline companion is listed
   as disconnected in Settings. Its schedule cannot wake it.
3. **Connect locally.** Follow [Orbithread MCP discovery](../../../agent/cmd/orbit/mcp.go) for the
   per-user `endpoint.json`. Require a live process and a loopback HTTP address with the expected port
   owner. Reject stale files, nonlocal hosts, userinfo, unexpected paths and redirects. Ignore system
   proxies for this connection. Never send a credential to a guessed port. If the selected platform
   cannot identify the listener reliably, stop and surface the discovery failure.
4. **Review in Settings.** Show the unverified app name, ID, proposed actions, each grant and its
   effect. Show the exact site origin separately if requested. A matching request code in the companion
   and Settings helps identify the right request. A card may open this screen. Only an unlocked local
   dashboard can grant access. Denial leaves nothing installed.
5. **Bind the approval.** Orbit assigns an opaque installation ID and a high-entropy credential. Keep
   only its hash, compare in constant time and return the secret once to the authenticated poll. The
   companion stores the secret in its OS credential store. Keep provider credentials entirely separate.
   A claimed ID, author or app name does not prove identity. The boundary protects Orbit's API. It
   cannot restrict the OS permissions of an independently installed program.

Store the local registry outside the old `extensions` array. Persist only the approved manifest,
installation ID, token hash, grants, enablement and reminder settings. Keep delivery counters in a
small per-user file written atomically so the scheduler does not rewrite configuration every minute.
Restrict both files to the OS user. Omit registry internals from [publicConfig](../../../agent/internal/server/api.go),
paired-device snapshots, logs, exports and sync. Send only sanitized local status to Settings. Never
store prompts, answers, cookies, account identifiers or raw payloads in the Orbit registry or delivery file.

### Manifest and negotiation

```json
{
  "protocol": 1,
  "id": "example.breaks",
  "name": "Break timer",
  "version": "0.1.0",
  "description": "Offer a short break on this Mac.",
  "required": ["island", "commands"],
  "optional": ["schedule"],
  "actions": [
    {"id": "break", "title": "Take a break", "triggers": ["manual", "scheduled"]}
  ]
}
```

- Require a stable, lowercase, dot-separated publisher and app ID, at most 96 ASCII characters.
  Reserve Orbit's own IDs. Action, card and button IDs use letters, digits, underscore and hyphen,
  at most 40 characters. Reject duplicates within their parent, conflicting grants, executable fields
  and unrecognized trigger types. Limit manifests and all other JSON bodies to 64 KiB, names to
  40 characters, descriptions to 240, actions to 16 and titles to 60. Reject unsafe control characters
  and direction overrides. Render plain text and approved symbols only.
- `protocol` selects a major version. `version` describes the companion release. Refuse an unsupported
  major or required grant before prompting. A client may omit unsupported optional grants. Report
  effective grants and available presenters in both `me` and `hello`. Ignore additive response fields.
  A client must use only the intersection of requested, approved and currently supported capabilities.
- `commands` exposes the listed actions, `island` permits the installation's own cards, and `schedule`
  lets the user schedule an action already approved for the Island. The user sets the hours.
  A scheduled trigger is unavailable when any dependency is missing. Without `schedule`, manual launch
  works. A request for hosted content also needs the separate `site` permission below.
- An update with the same actions, identity, site and permissions may reconnect with the existing
  credential. A new identity, origin, action or grant needs fresh approval. A second unauthenticated
  request for an existing ID must never replace an installation. Show a distinct **Replace connection**
  decision for a lost credential. Rotate it only on approval and clear old streams and pending work.
  A declined update leaves the previously approved manifest unchanged.

### Transport

Use `/api/ext/v1` on Orbit's existing plain loopback listener. Leave `/api/x/v1`, `/api/extensions`,
the CLI control pipe and the MCP token format untouched. Register the new routes alongside
[Agent Link](../../../agent/internal/server/agentlink.go), with a separate authenticator.

For every service request require a loopback peer on this PC, a valid local Host, no browser Origin,
no cross-site fetch, and no forwarded or paired transport. On connect and poll, require the strict
[peerIsUser](../../../agent/internal/server/session.go) check. Fail closed if the OS cannot identify
the caller. The permissive dashboard check assumes a separate launch credential and is unsuitable
here. Reject dashboard cookies, device credentials and local or remote agent tokens as extension
credentials. Authenticate the installation from its bearer token alone, never a caller-supplied owner ID.

| Method and path under `/api/ext/v1` | Contract |
| --- | --- |
| `POST /connect` | Send the manifest and `X-Orbit-Local-Extension: 1`. Return 202 with a request ID, matching code, secret poll token and a 300 second expiry. Permit four pending requests per user. Rate-limit repeated prompts. |
| `GET /connect/{request}` | Poll with the poll secret as bearer, no more than once every two seconds. Return 202 while pending, 403 on denial, 404 for a wrong, expired or consumed secret. Approval returns 200 with the installation ID, credential and effective grants once. Set `Cache-Control: no-store`. |
| `GET /me` | Return only this installation, version, enablement, effective grants, presenters and limits. Use the installation bearer here and on all remaining service routes. |
| `GET /events` | Open one server-sent event stream. A new connection replaces the previous one. Send `hello` with a fresh stream generation, then a comment every 20 seconds and typed events as needed. |
| `POST /runs/{run}/reply` | Acknowledge an event and return its result atomically. Accept the current generation and one of `offer`, `card`, `site`, `finish` or `unavailable` as allowed by the run state. An acknowledged duplicate with the same content returns the previous acceptance and cannot create another card. |
| `PUT /cards/{key}`, `DELETE /cards/{key}` | For noninteractive status cards such as build progress. Require `island`, a revision and finite lifetime on put. Replacing an existing status card does not reannounce it. Delete is idempotent. A status update cannot replace an interactive run or open a site. |

Manage approval separately with [localOnly](../../../agent/internal/server/gate.go) and existing
dashboard origin and session checks. Under `/api/local/extensions`, use `GET /` for sanitized status,
`POST /pending/{request}` for the explicit allow or deny decision, `PATCH /{installation}` for enablement
and grants, `PUT /{installation}/schedule/{action}` for timing, `POST /{installation}/run/{action}`
for manual launch, and `DELETE /{installation}` for removal. The global switch uses the existing feature
settings mechanism. Make it possible to revoke and remove while switched off. The quick launcher can
open an action through an already unlocked session or request unlock. It may not bypass approval.

Use stable errors without request bodies. Return 400 for malformed input, 401 for a rejected installation
credential, 403 for insufficient authority, 404 for absent or other-owned resources, 409 for a stale
generation, revision or conflicting reply, 413 for an oversized body, 429 with `Retry-After` for a
limit and 503 while temporarily unavailable. Apply separate budgets for connect attempts, status
updates and actions. A flood of status updates must not consume the budget for a pending answer.

### Runs and interactive cards

Each service installation has a single active interaction. The host serializes commands, scheduled invitations
and button presses. A second manual launch of the same action resumes the open run. For a different
action, offer to close the old one first. Never infer that an interrupted action completed.

| Event | What Orbit does | What the service may return |
| --- | --- | --- |
| `invoke` with `trigger: scheduled` | Evaluate timing and availability first. Create one run for this slot. | A plain `offer` with a title, short body and start label, `finish` for no work, or `unavailable`. No prompt may take focus or open a page. |
| `invoke` with `trigger: manual` or `start` after an invitation | Record the explicit user gesture and bind it to this run. | One interactive `card`, a previously approved `site` by key, `finish`, or `unavailable`. |
| `action` | Validate the installation, run, visible revision and allowed button ID. Consume the button once and disable it while waiting. | The next `card` with a higher revision, `finish`, or `unavailable`. |
| `dismiss` | Withdraw the prompt and end its run. Tell the service why. | No further UI for this run. Snooze and skip are host decisions. Dismissal never means an answer. |

An example stream record and reply for a manual action follow. They illustrate the hosted path.

```text
event: invoke
id: e7
data: {"generation":3,"run":"r2","action":"break","trigger":"manual"}
```

```json
{"generation":3,"event":"e7","kind":"site","site":"stretch"}
```

Post the reply to `/api/ext/v1/runs/r2/reply`. Only accept a site key declared on that action in the
approved manifest. A response cannot supply a new URL. Opening or folding a site is a presentation
event. Orbit never reports a page open, navigation, close or timeout as completion of an action.

A service with no website can return a card instead, for example a local reminder to take a break.

```json
{
  "generation": 3,
  "event": "e7",
  "kind": "card",
  "revision": 1,
  "title": "Stretch break",
  "text": "Take a short walk?",
  "ttlSeconds": 120,
  "buttons": [{"id": "done", "label": "Done", "primary": true}]
}
```

Orbit supplies the approved name, source icon and namespace. Titles are at most 80 characters, body
text 300, button labels 24, with at most four unique buttons and one primary. Accept optional
`progress` in the range 0 to 1. Enforce a finite TTL of 5 to 600 seconds, default 120. Do not expose
system-only card types, secret reveal flags, screen-sharing exemptions, local files or raw markup.

### Presentation and delivery

- [PR #75's Shelf](../../../agent/internal/platform/islandmacshelf.go) has a 430 point minimum width,
  a 35 point minimum header and five tools. [Ordinary notification text wraps](../../../agent/internal/platform/mediaisland_darwin.go).
  Use a normal invitation and a command in Shortcuts. Keep the existing tools, selected tab, call
  controls, camera clearance and nonactivating hover behavior. A non-notch display can keep its
  invisible reveal area. Show a scheduled prompt on at most one eligible display.
- [ShowCard](../../../agent/internal/server/island_cards.go) limits the queue to eight, caps buttons at
  four and normally removes an ordinary card before dispatching its click. It may drop a new card
  without reporting visibility. Add an explicit admission and first-visible acknowledgement for
  scheduled work. Never charge an invisible or immediately evicted invitation to the daily limit.
  Limit a service to three cards including its active run. Reject excess status cards. Extensions
  may not displace calls, consent prompts, meetings, codes or screenshots.
- Give each visible revision an opaque click identity. The current code checks stale meeting clicks
  specially. For extensions, validate the visible identity before looking up or removing the callback.
  Consume it once under the state lock, then do network and UI work outside that lock. Updating a
  card keeps its place. A queued click on a previous question cannot operate the next one.
- The [old event queue](https://github.com/pyANSH/orbit/blob/fae83eac49d7251131a5b9736a038f5395e90931/agent/internal/server/extensions.go#L229-L252)
  dropped its oldest event when full. Keep one outstanding actionable event per run until replied to,
  expired or withdrawn. Never evict it for a status update. Retain the most recent accepted event ID
  and result through run expiry for duplicate replies. A lost HTTP acknowledgement must not reopen
  a site or apply a command twice.
- If the stream breaks, mark the service disconnected and remove its actionable controls. On reconnect
  send a new generation, reconcile the current run and reissue only an unexpired pending event with
  its original event ID. The service deduplicates by installation and event ID across generations.
  Require a new user gesture to open a page after a disconnect. Never replay a provider write.
  If the host process restarts, discard in-memory runs and ask the user to resume through the service.
  Persist only the delivery record described below.
- Recheck permissions on every reply and immediately before presentation. Revoking a grant cancels
  work that depends on it. Disabling a service closes its stream and views, removes commands and
  cards, and stops scheduling. An old generation cannot complete work after re-enable. Removing it
  also invalidates its token and clears local consent, schedule, counters and any private website
  store. Stop watchers and close streams before waiting for HTTP shutdown.

## Scheduling

The user enables reminders per action. Store a local start and end time, the maximum number
of automatic invitations per schedule day, and a minimum gap. Proposed example settings are 09:00 to
18:00, three invitations and 90 minutes. A time-only service needs no provider access to suggest a
session. A service with an authorized due signal can instead finish a scheduled run silently.

1. Divide the window into as many slots as the daily cap. With the example settings, the slots start
   at 09:00, 12:00 and 15:00. Use the Mac's timezone. For an overnight window the schedule day is the
   local date it starts on. Treat the end as exclusive and reject equal start and end times. A repeated
   wall-clock slot during daylight saving still has one identity. Skip a missing slot once its end passes.
2. Check on startup, wake, changes to the relevant local state and once a minute while enabled. Do no
   provider polling on that timer. Derive a slot key from installation, action, local date and
   intended local slot start. After sleep consider only the current slot. Keep the last visible time
   as an absolute instant so moving the clock back cannot shorten the gap. Changing settings must
   not reset today's count or skip flag.
3. Defer while the extension is offline, the Mac is locked or idle, Orbit is off or paused, privacy
   mode or sharing is active, the Island is disabled or snoozed, Do Not Disturb is active, a call or
   meeting is in progress, a display is presenting, or a higher-priority interaction owns the Island.
   Recheck before showing. Use [privacy state](../../../agent/internal/server/privacy.go),
   [Do Not Disturb](../../../agent/internal/server/dnd.go), [Island preferences](../../../agent/internal/server/media_island.go)
   and [Mac input recency](../../../agent/internal/platform/system_darwin.go). Start with 5 minutes
   without input as idle. Never send an extension a window title, meeting name, screen contents or
   calendar details. A missed window expires quietly.
4. Reserve a pending slot before dispatch. Once the presenter acknowledges visibility, atomically
   record the slot, last visible time and count. An explicit silent finish consumes the slot without
   adding to the count. Release a rejected presentation for reconsideration within the same slot.
   If a crash leaves a reservation ambiguous, skip that slot rather than deliver a duplicate.
5. **In 20 min** replaces the current invitation once. Treat it as a user-requested follow-up, outside
   the automatic gap and count. Keep all privacy checks. Drop it at the window end. A follow-up
   supersedes another invitation due at the same time and resets the automatic gap. **Skip today**
   clears the snooze and suppresses the remaining schedule day. Dismissal suppresses only this slot.
   Persist these outcomes across restarts.
6. **A manual start** bypasses the schedule, snooze, daily cap, idle and Do Not Disturb. It cannot override
   a disabled grant, lock, privacy, active screen share or a call that owns the Island. Offer the
   settings action when Shortcuts is hidden. A manual start cancels any pending duplicate and starts the
   minimum gap without consuming a scheduled invitation.

## Hosted sites

A site installation or the optional service `site` grant represents one reviewed HTTPS destination.
Display the true origin in host-owned controls.
Require fresh consent when the origin, entry path or allowed login hosts change. Reject arbitrary
URLs from replies, cleartext, loopback, private-network destinations, local files, custom schemes,
download prompts and unapproved top-level navigations. Unknown site keys are unsupported.

Only **Start** or a manual command can present a website. Give each installation its own persistent
WebKit store, a new configuration and a restricted navigation delegate. Never load an external page
in the dashboard's web view or expose dashboard cookies, script handlers, clipboard APIs, native
commands or local files to it. Do not inject scripts, inspect answers, rewrite provider traffic or
embed untrusted HTML in an Orbit card. The page may run its own JavaScript and use its own first-party
storage. Keep its view alive across collapse. Return focus to the prior app on collapse. Hide it
immediately on lock, sharing or a call. Require a deliberate resume.

An external browser is a separate, explicit handoff. Its profile, cookies, retention and tabs belong
to that browser. Removing an Orbit extension does not sign out a browser. Open the fixed entry URL only. Never pass a login redirect between browsers.

## Other service permissions

These are separate follow-up capabilities from the smaller implementation. Advertise each only when
implemented and tested. Site installations need none of them.

| Grant | Route and limits | Acceptance test |
| --- | --- | --- |
| `notify` | `POST /notify` for a local notification with an installation-scoped replacement ID, title and body. Honor mute, pause, privacy and Do Not Disturb. Start with ten per minute. | One local entry. No remote delivery, arbitrary link or impersonated sender. |
| `broadcast` | With `notify` only, permit explicit `devices: "all"` through the existing trusted notification path. Keep `here` as the default. | Reject with either grant missing. Verify recipient trust, quiet behavior and deletion before enabling. |
| `devices` | `GET /devices` returns name, device kind, online state and battery. No addresses, pairing secrets, remote actions or application activity. | Compare an allowed reply with a denied one. Removing the grant immediately stops enumeration. |

## Acceptance checklist

- [ ] A fresh install is silent. An upgraded MCP client stays connected. Every retired route in
  [agentlink_test.go](../../../agent/internal/server/agentlink_test.go) remains inaccessible.
- [ ] Reject a browser, another OS user, unknown peer, wrong host, paired machine, spoofed extension ID,
  expired poll, unauthorized capability, duplicate ID, oversized body and stale event generation.
- [ ] Two test services can use the same action and card IDs. Disabling one during a pending click hides
  only its UI. A second stream cannot receive stale private actions from the first.
- [ ] A full queue, an incoming call and a delayed renderer leave the delivery count correct. Check
  snooze, reboot, changed timezone, overnight windows and both daylight-saving transitions with a fake clock.
- [ ] A local demo card and an approved web action both work. No site loads before a gesture.
  Unavailable capabilities have a named fallback or a clear unavailable state.
- [ ] A second provider can use the same flow without edits to the scheduler, event loop or Island layout.
  The user can remove it and clear its site data without affecting the first provider.
