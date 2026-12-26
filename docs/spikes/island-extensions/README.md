<!-- SPDX-License-Identifier: GPL-3.0-or-later -->

# Restore local extensions for the Island

**Proposal for review.** This plan starts at [PR #75](https://github.com/pyANSH/orbit/pull/75), revision
`68c259f5`. It changes no running behavior. The proposed [host contract](CONTRACT.md) defines what an
extension can ask Orbit to do and how the user can revoke access.

## What the user should be able to do

In **Settings > Island > Extensions**, choose a local manifest. Check its destination and sign-in
hosts, then add it. Its action appears in Shortcuts and Settings. Reminders are optional. When
an invitation arrives, the user can open the site, snooze it or skip the day. Opening manually
works independently of the schedule.

Ship an empty registry. No new Island tab, account prompt, background requests, bundled
providers or changes to Orbithread MCP are needed. A site author can distribute a small data file
independently of Orbit. There is no URL for Orbit to poll for updates.

## Design decision

Start with a **site extension**. A local JSON file declares a name, one HTTPS destination, an
action label and optional display preferences. The user installs it on one Mac. Orbit handles
timing, presentation and a separate WebKit store. The site controls its own interface, sign-in
and data. Orbit cannot tell whether the user finished anything there.

For work that needs a live data source or custom buttons, restore **service extensions** in a
later release. A service is a separate program that connects over loopback. The second path can
reuse the user-facing controls and scheduling rules without giving a website a native bridge.

```text
Settings          choose file, check hosts, add, set times, disable or remove
Shortcuts         run the installed action
Scheduler         local invitation, snooze or skip
       |
       v
Orbit action      check permission and interaction priority
       |
       +--- site       explicit click, isolated WebKit view
       +--- service    loopback event, companion reply, Orbit draws a card
```

### What to recover

| Evidence | Decision |
| --- | --- |
| The [4.8 release notes](../../../CHANGELOG.md#480) connect the original removal to separating Orbit and Forge. They list process extensions, Home panels, commands and Settings among the removals. | Keep the two apps independent. Orbit never downloads, starts or restarts another author's program. |
| The smaller version returned in [d02af940](https://github.com/pyANSH/orbit/commit/d02af9406f810693fb5aa9ea71da555bec674250). Its [last guide](https://github.com/pyANSH/orbit/blob/fae83eac49d7251131a5b9736a038f5395e90931/docs/EXTENSIONS.md#not-back) explains the cost of process launching, Home panels and access to notes. | Port the approval flow, manifest checks, permission switches, command discovery, event stream, demo and tests selectively. Keep process hosting, permanent Home panels and notes access out. |
| [6fba918c](https://github.com/pyANSH/orbit/commit/6fba918c7cb2e089a1eb3e189ceedb59c37bfd67) removed the restored version before release. The commit gives no specific technical reason for removing it again. | Require a working first use case and a second independent example before expanding the API. Do not infer a security incident. |
| [Protocol section 36](../../PROTOCOL.md#36-extensions-v42--removed-in-51) reserves `/api/x/v1` for Orbithread MCP. [Agent Link](../../../agent/internal/server/agentlink.go) can also accept paired agent machines. | Give local extensions their own namespace, credentials and permissions. Never choose a caller type by inspecting a connect body. |
| [AtollExtensionKit](https://github.com/Ebullioscopic/AtollExtensionKit) separates the app and activity host, with approval and priority in the host. [Raycast manifests](https://developers.raycast.com/information/manifest) give commands stable names and declare background work. | Reuse those ideas. Keep Orbit's language-independent local transport and let the user choose reminder times. No store, script runtime or vendor SDK dependency is needed. |

### What extensibility means here

- An author can add a new site without changing a source file or signing an app. The only supported
  installation format in the first release is [a data-only manifest](CONTRACT.md#site-extensions-for-the-first-release).
- Define an action once. Orbit owns discovery, identity and accessibility. A user can turn off
  reminders while keeping the action. Websites receive no access to phones, microphones, notes,
  clipboard, dashboard commands or agent tools through this grant.
- For later services, account for all five permissions in the smaller model. Restore cards and
  commands first. Local notifications, explicit cross-device broadcast and a minimal device list
  each need separate grants. Never inherit historical permissions.
- Target the Developer ID Mac build on PR #75. Keep the protocol platform-neutral. Windows needs
  renderer and launcher verification. The [Mac App Store build](../../BUILDING.md) needs its own
  sandbox and startup checks. A platform must advertise only presenters it implements.

## Implementation order

The first implementation PR can ship the site path on its own. Stack it on this proposal, which
targets #75. Recheck the diff when a base merges. The later
service work has its own acceptance tests and should not delay the first site installation.

### 1. Restore opt-in actions

Add a per-device registry, an import flow and a local settings API in `agent/internal/config` and
`agent/internal/server`. Add an Extensions section and search entry to the dashboard's Island settings.
Keep [old configuration migration](../../../agent/internal/config/config.go) intact. Publish enabled
actions through [shortcut assembly](../../../agent/internal/server/media_island.go) and
[Mac Shortcuts](../../../agent/internal/platform/islandmactools_darwin.go). A user with Shortcuts hidden
can launch from the settings row.

**Acceptance.** Importing a valid manifest makes a manual action available without visiting the site. Disabling it
withdraws the action and hides the page. Remove also clears its private WebKit data. An old Orbit
config retains its MCP connection and gains no extensions.

### 2. Open the real page inside the Island

Add a dedicated top-level WebKit view using [the Mac bridge](../../../agent/internal/cocoa). Keep
the dashboard's navigation and session rules intact. Give the page keyboard focus only on a deliberate
start. Reuse the view on collapse and resume. Open external browsers only on a separate user action.

**Acceptance.** A site with its own sign-in fits inside the view. Keyboard editing, scrolling and
navigation work without activating the dashboard. A second site gets an independent store.
Removing the first clears only its login. A blocked redirect offers a way back to the approved entry.

### 3. Schedule invitations

Add a context-bound scheduler, local delivery record and card admission check. Reuse the time helpers
in [rules.go](../../../agent/internal/server/rules.go) and the restart pattern in
[digest.go](../../../agent/internal/server/digest.go). Keep this independent of Smart triggers and AI agents.

**Acceptance.** Fake-clock cases cover quiet periods, gap, snooze, skip, wake, midnight, clock changes
and daily limits. A timer never opens a website. Both starts reach the same action.

### 4. Restore separately running services

When an extension needs live actions, add a distinct service switch, pending approvals, grants,
one-time credentials, event stream and revision-bound card replies. Follow
[session.go](../../../agent/internal/server/session.go) and [gate.go](../../../agent/internal/server/gate.go).
Port the useful cases from the [previous tests](https://github.com/pyANSH/orbit/blob/fae83eac49d7251131a5b9736a038f5395e90931/agent/internal/server/extensions_test.go).
Add the approved commands to the [launcher](../../../agent/web/ui/src/components/Launcher.svelte)
and [palette](../../../agent/web/ui/src/lib/palette.ts).

**Acceptance.** A standalone demo connects and updates a card. A stale click, queue overflow,
disconnect or revocation cannot affect a later action. No credential crosses into the MCP API.

### 5. Prove reuse and restore the remaining permissions

Try a second site and an independent service with a different action. Add the remaining service
permissions in [the contract](CONTRACT.md#other-service-permissions) separately. Supply a versioned
developer guide and an out-of-process sample.

**Acceptance.** Adding a site requires only a file and explicit local approval. Revoking one installation
leaves the other intact. Device access and broadcast stay unavailable until explicitly granted.

## Verification and rollout

1. Use deterministic Go tests for configuration, transport, grants, card ownership, scheduling and a
   loopback demo service. Include MCP regression tests, cross-user denial and duplicate delivery.
   Use fake platform hooks and a fake provider. Do not connect to installed media apps or personal accounts in CI.
2. Exercise the affected dashboard routes, search, toggles, launcher entries and old settings links with
   mocked state. Test the Mac layout and actions with the existing platform fixtures. Manually check
   VoiceOver, keyboard input, focus return, multiple displays and a real call only in an agreed device session.
3. At implementation time, update [the wire protocol](../../PROTOCOL.md), [feature matrix](../../MAC-FEATURES.md),
   [transparency notes](../../TRANSPARENCY.md), [privacy policy](../../../PRIVACY.md) and
   [deletion guide](../../DATA-DELETION.md) for the behavior that actually ships. Document supported versions,
   lifecycle, limits and failure codes. Include a sample that uses no provider accounts.
4. Disable an installation to withdraw its commands, cancel timers and close its views and streams. Keep
   approvals dormant for re-enabling. Removing an installation also removes its local state. An older
   Orbit binary should continue to recognize only its existing MCP connection. Never downgrade by
   rewriting new grants into the retired extension list.

## Boundaries

A public directory, remote installation, automatic updates and provider-specific API clients
are separate decisions. The framework can ship without any of them. Keep private manifests and
site data outside the repository and release artifacts.
