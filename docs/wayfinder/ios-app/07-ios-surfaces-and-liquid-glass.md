---
id: 07
title: iOS 26 replacements for Android surfaces, and Liquid Glass with Orbithread tokens
labels: [wayfinder:research]
status: resolved
assignee: yash
blocked_by: []
---

## Question

Map each Android surface Orbithread uses to its iOS 26 counterpart: home-screen widgets (interactive WidgetKit), Quick Settings tiles (Control Center controls / ControlWidget), app shortcuts (App Intents, Shortcuts, Siri, Spotlight, Action button), the ongoing notification (Live Activities / Dynamic Island), share sheet target (Share Extension), swipe actions, pull to refresh. Then Liquid Glass: the SwiftUI APIs (glassEffect, GlassEffectContainer, tab bar and toolbar behaviour, sheets), Apple's guidance on custom colour, tint and branding on glass, and how Orbithread's tokens (`design/tokens.json`, `docs/DESIGN.md`: status colours, battery levels, Geist font) can apply without breaking the material. Cite Apple docs and HIG.

## Answer

Resolved 2026-11-05. Findings: branch `research/ios-surfaces-and-liquid-glass` (commit ade555b, local, not pushed), file `docs/research/ios-surfaces-and-liquid-glass.md`.

- The ongoing "Orbithread · 3 of 6 online" notification needs no replacement: it exists only because Android requires it for the foreground service. A Live Activity is the wrong substitute (8 h active, 12 h on the Lock Screen, no network access of its own); Live Activities fit short tasks such as transfers, ringing and media links.
- Once the app is suspended, ringing, receiving files and clipboard, and Live Activity or widget updates all need APNs (see the push ticket).
- Most surfaces map closely: interactive widgets with App Intent buttons; Control Center, Lock Screen and Action button controls; 4 Home Screen quick actions plus up to 10 App Shortcuts (Siri, Spotlight); a Share Extension.
- Gestures follow iOS: pull to refresh replaces Android's pull-to-open-palette, the palette becomes toolbar search, the long-press radial menu becomes a context menu. The card swipe described in DESIGN.md is not in the current Android code.
- Glass is for controls only (Apple: "Don't use Liquid Glass in the content layer"). Device tiles and lists stay solid in Orbithread's colours, which is where brand colour lives. On glass, colour is limited to the one primary action, status indicators and the destructive confirm.
- Tokens: surfaces, text, status colours, spacing, rings and springs carry over. Drop the `glass` token; system capsules replace the 12 pt button radius; type sizes map to Dynamic Type text styles. Geist stays in app content; system chrome, widgets and controls use SF Pro.

Open: light-mode status colours fail contrast as text (`warn` is 2.81:1); how the near-white accent looks on a prominent glass button; whether "Send clipboard" can read the clipboard from a control without opening the app; iOS 26 or 27 minimum (swipe actions outside lists need 27); tab bar or not.
