---
id: 10
title: How do the compact pill, the settings card and the call island look in the notch style?
labels: [wayfinder:prototype]
status: closed
assignee: claude
blocked_by: [04]
---

## Question

The opening is settled for the media card (How should opening from the bar feel?). The Island has other shapes: the compact pill (shown while something plays when the card never hides), the settings card, and the call island, which today stacks with the media island. With the media island in the notch, and on every display (Where can the notch-style Island go, if not the top centre?), what does each look like, on which display does the call island appear, and do they morph with the same spring and close?

## Resolution

Variant A, "wings": the small shapes widen the notch sideways at the notch's own height, and the big shapes are the black card growing out of the notch.

**Small shapes (wings).** Nothing hangs below the menu bar until the card opens.

- **Compact pill** (something plays and Hide after is Never): about 300 points wide. The album art (20 points) is on the left of the notch and a playing indicator on the right.
- **Folded call** (replacing the green pulsing bar): about 250 points wide. A pulsing green dot is on the left and the call time on the right.
- **Waiting card** (replacing the bar tinted with the card's colour): about 250 points wide. The card's icon in its colour is on the left and a short word on the right (for a sign-in code, "Code").

**Big shapes.** Each is a black card 420 points wide, growing from the notch with only its bottom corners rounded:

- **Settings card:** the media card grows taller to hold the chips.
- **Call:** ringing, answering, active and ended replace the media card in the notch while the call lasts, as the call island takes priority today. There's no separate call window and no stacking. It morphs with the same spring and close as the media card.
- **Island card** (a sign-in code, a meeting, a timer): it shows in the same card, above the media part as today.

**Where a call shows:**

- While it rings, it shows on every display's notch or invisible pill at once.
- Once answered, declined or folded, it stays only on the display the pointer was on.

**Rejected:** a tab hanging under the notch (B, which covers a strip of the window below), and a notch that only glows (C, which says nothing until you point at it).

**Prototype:** `agent/mac/prototype-island-shapes/index.html` (open it in a browser; `#v=0&s=folded` jumps to a variant and state). It's committed on the local throwaway branch `prototype/island-shapes`, which isn't pushed or merged.
