# Orbithread design

Look and feel copied from Forge (shadcn "zinc", Geist): near-black canvas, 1 px hairline borders, no shadows,
white primary button, small muted meta text, generous spacing, nothing decorative. Calm, dense, fast.

## Tokens

| token | dark (default) | light | use |
|---|---|---|---|
| `bg` | `#09090b` | `#fafafa` | canvas |
| `board-bg` | `#09090b` | `#eeeeef` | board and page backdrop |
| `surface` | `#131316` | `#ffffff` | widgets and pages |
| `raised` | `#1c1c20` | `#f4f4f5` | controls and menus |
| `raised-hover` | `#232328` | `#ececee` | hover and pressed controls |
| `line` | `#27272a` | `#e4e4e7` | borders and dividers |
| `text` | `#fafafa` | `#09090b` | primary text |
| `muted` | `#a1a1aa` | `#52525b` | secondary text and icons |
| `faint` | `#8b8b94` | `#6b6b74` | tertiary text |
| `live` | `#34d399` | `#059669` | live activity |
| `ok` | `#22c55e` | `#16a34a` | charging |
| `warn` | `#eab308` | `#ca8a04` | low battery |
| `amber` | `#f0b64a` | `#f3bd55` | question background |
| `amber-text` | `#211706` | `#211706` | text on amber |
| `bad` | `#f97316` | `#ea580c` | very low battery |
| `danger` | `#ef4444` | `#dc2626` | destructive actions |
| `accent` | `#fafafa` | `#18181b` | primary button |
| `accent-text` | `#09090b` | `#fafafa` | primary button text |
| `offline` | `#52525b` | `#a1a1aa` | offline dot |
| `glass` | `#18181bcc` | `#ffffffcc` | translucent panel |

- Font: **Geist** (web: `agent/web/ui/public/fonts/geist.woff2`, variable; Android: `android/shared/src/main/res/font/geist_*.ttf`).
  Fallback `system-ui, 'Segoe UI Variable', 'Segoe UI', sans-serif`. Numbers use `font-variant-numeric: tabular-nums`.
- Sizes: base 14, meta 12–13, section label 11 uppercase `letter-spacing:.06em` muted, title 18–20 weight 600.
- Radius: cards 12, buttons/inputs 8, pills 999. Spacing on a 4 px grid; card padding 14–16; list gap 8.
- Logo: Orbithread's own, a ring with the island (a pill) riding it at the upper right: ring `text`, pill `live`, or all
  one colour where icons are tinted. `design/gen-logo.py` writes every logo file and app icon from one drawing
  (`design/logo.svg` app icon, `logo-mark.svg`, `logo-mono.svg`); 16–32 px get their own pixel-snapped drawings.
- Icons: lucide (ISC), stroke 2 (1.75 at ≥ 20 px), 16–18 px, color `muted` unless active.
  Web: `design/icons/*.svg` inlined. Android: `@drawable/ic_*` in the `shared` module (white strokes, tint them).
- Motion: 120–160 ms ease-out on hover/press/expand only. No spinners longer than needed; use a 1 px top progress line.
- Status dot: 8 px circle, `ok` online, `offline` offline. Battery: `83%` tabular + small battery glyph;
  color `text` normally, `warn`/`bad` when low, `ok` bolt when charging. Desktop without battery: plug glyph + "AC".
  Dashboard cards: status text over a 40×4 bar (fill `muted`, `warn`/`bad` when low, `ok` while charging/full, the
  charging fill pulses); texts `Charging · 64%`, `Full`, `Unplug — 80%`, `64%`; offline = last level in `faint`.
- Network meta: `Wi-Fi · Home · 34 ms`, `Ethernet · 12 ms`, `Cellular`, `Offline · seen 2 h ago`. Dashboard: a 12 px
  transport glyph first (wifi / ethernet / cellular / bluetooth / globe = Tailscale), the SSID instead of "Wi-Fi",
  4 signal bars after it, `via Bluetooth` / `via home network` for phones on those transports.

## Desktop board

The board replaces the earlier Windows dashboard and desktop Home layout described below. Home in the
bar now means smart devices. The board and its pages share a background. Cards use the surface colour.

- Keep each bar button in place when it becomes Close. As space runs out, shorten the chips, hide area names,
  tighten the gaps, shorten Search, then hide offline devices and finally the rest of the device rings.
- Pages open below the bar. The board keeps its scroll position and stops accepting input until the page closes.
  Move focus into the page and return it to the opener. Search floats above the board. Setup, screen control,
  phone windows and the camera need the whole window.
- Below 560 px the area buttons move to the bottom and the grid has four columns. At 560, 920, 1500 and
  2150 px the grid grows to 8, 12, 16 and 20 columns. Keep a layout for each width in the browser.
- A device opens from its picture. Switch devices with the strip, arrow keys or a swipe. Skip movement with
  reduced motion or power saver. Keep the controls available when a picture is missing.
- Show the same device drawing as on iPhone. A chosen picture takes its place. Show the wallpaper on
  the drawing’s screen while the device is online and dark glass while it sleeps.

## Windows app (dashboard in a WebView2 window, 420×720 default, resizable, min 360×520)

```
┌───────────────────────────────────────────┐
│ [◎] Orbithread                    ⟳   ⚙        │  header: logo tile 34 px (Orbithread's logo), title,
│     Desk PC · 100.64.100.16 · 4 of 6 online │  meta line muted; icon buttons right
├───────────────────────────────────────────┤
│ DEVICES                                    │  section label
│ ┌───────────────────────────────────────┐ │
│ │ 🖥  Desk PC  (this PC)         ● AC    │ │  row: kind icon, name, dot, battery/AC right
│ │     Ethernet · 192.168.1.20            │ │  meta line
│ └───────────────────────────────────────┘ │
│ ┌───────────────────────────────────────┐ │
│ │ 💻  Laptop                     ● 64% ⚡ │ │  click row → expands action bar in place:
│ │     Wi-Fi · Home · 18 ms               │ │
│ │  [⏻ Shut down][↻ Restart][☾ Sleep][🔒] │ │  ghost buttons (panel bg, line border, 32 px high)
│ │  [⋯ more]                              │ │  more: hibernate, sign out, screen off, cancel, media, custom
│ └───────────────────────────────────────┘ │
│ ┌ 📱 Pixel 8                    ● 81%   ┐ │
│ │   ├ 🎧 Galaxy Buds2 Pro           70% │ │  accessories indented under their host, 13 px
│ │   └ 🖱 MX Master 3S                85% │ │
│ └───────────────────────────────────────┘ │
│ OTHER ON TAILNET (2)                ▸      │  collapsed group of tailscale/manual non-agents
└───────────────────────────────────────────┘
```

- Device list (v2.6): groups **Charging** (label `ok`, bolt) → **Online** → **Offline**, label 11 px uppercase `faint` +
  count pill; the group label is dropped when "Online" is the only group. Card: 36 px kind tile (radius 10, `text` 7 %
  tint) with the status dot on its corner (2 px `panel` ring), name + battery column, network line, then optional
  12 px lines (note `bad`, pending timer `warn` glyph, now playing with a small `ok` equaliser), accessory chips
  (22 px pills on `bg`: glyph, name, battery), then the top 3 actions in one row (equal widths, labels shorten, never
  wrap) + the expand chevron. Charging cards get a faint `ok` border. A charging accessory also gets a small card in
  Charging (click → its host). Reorders slide 260 ms (FLIP), new cards fade in; nothing moves with reduced motion.
  Loading = skeleton cards; ≤ 440 px (tray flyout) = compact padding, 3-column Quick, no key hints; ≥ 820 px = two
  card columns, max width 960.
- Destructive buttons: first click turns the button `danger` with label "Confirm?" for 3 s; second click sends.
- Offline device with wake info shows a single primary button `⚡ Wake`.
- Toast (bottom center, panel bg, line border, 2.5 s): "Laptop is going to sleep".
- Settings sheet (slides over, same window), in categories (`lib/settings.ts`): General, Appearance; Devices (Pair a
  device, Paired devices, Permissions); Features (Modules, Island, Sync, Focus, Clipboard & screenshots); Advanced
  (Connections, App lock, Integrations, Labs); About. ≥ 680 px: a 216 px sidebar (search on top, groups, the open
  category filled) beside one category, up to 1040 px wide. Narrower: the category list as grouped rows with a
  chevron and a current value (theme, paired count, lock); a category opens over it, Back or Esc returns. `/`
  searches every setting by name and keywords; a match opens its category, scrolls to the row and tints it for
  1.6 s. Deep links (`settings:<anchor>`) open a category or a row inside one.
- Settings → Island, the look (docs/SYNC.md 2f): a live preview of the island at rest and open, with *Try it*; then
  three groups (At rest, Open, Colour), each choice a row of small previews with its name under it (a radio group,
  the picked one ringed in the accent). The previews draw from `GET /api/island/look`, so the page holds no
  geometry. Text on the island keeps 4.5:1 and icons 3:1 in every combination.
- Row overflow (⋯ on hover/expanded): Rename, Hide, Set Wake MAC, Remove (manual only).
- Empty state: "No other devices yet. Install Orbithread on your other PC and pair your phone." + `Pair phone` button.
- Remote (non-loopback) visitors without key: centered card "Enter network key" + input + Continue.

## Tray (Windows)

Left click: open/focus window. Right-click menu: `Open Orbithread`, `Notifications (n)` (opens the notification drawer), separator, `Lock`, `Sleep`, separator,
`Start with Windows ✓`, `Quit Orbithread`. Tooltip: `Orbithread — 4 of 6 online · 2 charging` (`· 2 charging` only when something charges).
Taskbar button (normal window): overlay = `danger` disc with the unread count in white bold (`9+` above 9); thumbnail
toolbar = previous / play-pause / next glyphs (white, near-black on a light taskbar), hidden without a media session.
One-time tip card at the top of the dashboard: panel bg, line border, radius 12, title 13 px + muted 12 px text,
primary `Taskbar settings` + ghost `Got it`.

## Android app

- Compose, dark scheme from the tokens by default (follows system; light scheme from light tokens).
- Top bar: logo tile 28 dp + "Orbithread" + meta "4 of 6 online"; actions Refresh, Settings. 1 dp progress line while syncing.
- List of device cards exactly like the web rows (icon, name, dot, battery, meta). Accessories indented below
  their host. Tap a card → modal bottom sheet: big name, meta, battery, then an action grid (3 columns of
  64 dp tiles: icon + label). Destructive tiles ask "Shut down Desk PC?" in an AlertDialog.
- Offline + wake info → sheet shows a single full-width white `Wake` button.
- FAB-less: "Add" is a text button in the top bar overflow → Add sheet: `Scan QR from PC`, `Enter address`,
  `Bluetooth device` (choose bonded devices to show in the widget/list), `Other device` (name + host for ping).
- Settings: Network key, Agents (list with remove), Widget devices (checkbox list, order = list order), Show Wi-Fi
  name (requests location permission), Report this phone (switch).

## Android widgets (Glance)

Both: background `bg` at 92 % opacity (`#EB09090B`), corner radius 20 dp (system radius on 12+), 12 dp padding,
Geist not available in Glance → system font, sizes 12/13/15 sp.

1. **Orbithread status** (`StatusWidget`, default 4×2, resizable 2×1 … 5×4). Header row: `Orbit` + `4/6 online` + refresh
   icon (14 dp). Rows (one per selected device): kind icon 14 dp muted, name 13 sp (ellipsize), dot, battery `83%`
   right aligned with tiny bar (36×3 dp, color by level), network glyph. Accessories show their parent name as
   meta in narrow layouts. Narrow (2×N): only icon + `83%` grid tiles.
2. **Orbithread control** (`ControlWidget`, default 4×1, resizable). Configured per instance to one device
   (config activity on add). Left: device name + dot + battery; right: up to 5 icon buttons
   (Shut down, Restart, Sleep, Lock, Wake). Destructive buttons use "tap again": first tap turns the icon
   `danger` + label "Tap again" for 4 s, second tap sends. After sending: button shows ✓ for 2 s or ✕ on error.

## Bluetooth accessories (phone and PC)

- The Wear OS app is gone (2026-11-04); a watch is a plain Bluetooth accessory. Every Bluetooth device paired with a
  phone or a PC is a small tile after its host: kind icon (headphones for earbuds/headphones, speaker, mouse, keyboard,
  gamepad for controllers, watch, tag for tracker tags, phone, `other`), name, battery joined to the meta line while
  connected.
- Meta line: connected → "With Desk PC"; disconnected → "Last connected 10:42 · this PC" (host "this PC" on its own
  dashboard). A known position adds a map-pin button (warn colour + "Left behind 2 h ago" only for a phone's
  accessories, which raise the left-behind alert; PCs don't).
- Ring button (bell → stop, ring sweep while ringing) only when the device lists `ring` (`caps`); otherwise no button.

## v2 UX: fast day-to-day use (applies to dashboard, phone app, widgets)

Principles: one tap for the common thing, two for anything else; no hunting in menus; state visible at a glance.

- **Home = action surface.** Top: "Quick" row of big buttons the user pins (default: Find my phone, Lock all PCs,
  Goodnight scene, Orbithread power saver, Send clipboard). Then device cards; each card shows status + its 3 most-used actions
  inline (learned from usage counts, editable via long-press/right-click "Pin action").
- **Command palette** (dashboard: Ctrl+K or just start typing; phone: search bar on top): fuzzy search over devices,
  actions ("lock laptop", "shutdown pc in 30"), scenes, contacts ("call mom"), settings. Enter runs it.
- **Keyboard shortcuts (dashboard)**: Ctrl+K palette, 1–9 run Quick buttons, R ring, M messages, C contacts/call,
  S screen, N notification drawer, Esc closes panels. Tray: left click opens the window; menu keeps Find my phone / Scenes / Lock.
- **Fewer confirmations**: destructive actions use a 5 s **Undo toast** instead of a modal wherever cancellation is possible
  (shutdown/restart are sent with a 10 s delay and Undo sends `cancel`); keep "hold to confirm" (600 ms) only where
  undo is impossible (logoff, hibernate on remote, scenes with those).
- **Smart defaults**: remember last-used choices (audio PC vs phone, which phone to call from, screen quality, file target);
  "Call" defaults to the phone that is online and in BT range.
- **Inline feedback**: every action shows a spinner on its button → ✓ / error text in place; no blocking dialogs.
- **Incoming events first**: incoming call / ringing / screen-share banners pin to the top with their actions; notifications
  and SMS show as a compact unread strip with reply/open.
- **Onboarding**: first run = 3 steps (pair phone by QR, pair other PCs, pick Quick buttons); empty states always say
  what to do next with a button.
- **Phone app**: bottom bar Home · Messages · Calls · Settings; swipe a device card left = lock/sleep, right = ring;
  long-press = full sheet. Quick Settings tiles: Send clipboard, Find phone, Run favourite scene.
  Widgets: Quick row widget (4 pinned actions) + status widget; App shortcuts (long-press icon): Find my phone,
  Lock PC, Goodnight, Send clipboard.
- Accessibility: 44 px / 48 dp targets, visible focus rings, contrast AA, reduced motion respected.
