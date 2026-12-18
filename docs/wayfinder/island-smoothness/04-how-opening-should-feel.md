---
id: 04
title: How should opening from the bar feel?
labels: [wayfinder:prototype]
status: closed
assignee: claude
blocked_by: [02, 07, 08]
---

## Question

With the animation approach from the animation research, what exactly happens when the mouse reaches the tucked-away Island, and how long until the card is open? Settle it for each tucked style: the notch (the card grows out of it in solid black), the invisible pill on displays without a notch, and the bar.

Settle by trying variants side by side:

- the first-contact reaction (the bar or notch brightens, swells, or both) and its size; with the invisible pill, whether anything appears before it opens
- the invisible pill's hover area: the 3-point top edge, as today, or a notch-sized area the height of the menu bar
- the rest before opening (around 100 ms; try a few values) and whether moving along the menu bar still triggers it too often
- the open spring's settle time (around 300 to 350 ms) and its overshoot, and the close duration

## Resolution

The Island is notch-style on every display, and opens like the prototype's variant C, unchanged.

**Tucked away:**

- **Display with a notch:** the Island is the notch. Pointing at the notch's own area (156 × 28 points on this Mac, read from `NSScreen.auxiliaryTopLeftArea`, `auxiliaryTopRightArea` and `safeAreaInsets`) is first contact.
- **Display without a notch:** nothing is drawn. Pointing at an invisible notch-sized area at the top centre (180 points wide, the menu bar's height) is first contact.
- **The visible bar is dropped:** there's no bar setting.

**Opening, from first contact:**

1. **Notch display:** the notch swells 16 points wider and 4 points taller (a quick spring, damping 0.55, response 0.22 s) and brightens slightly (white at 12 % opacity, over 90 ms). **Display without a notch:** nothing appears during the rest.
2. After a 100 ms rest in the area, the card grows out of the top edge in solid black, flush with the top. Only its bottom corners are rounded (radius 24), so the top stays square like the notch. The content sits below the notch's height and fades in from 60 to 220 ms after the open starts. Leaving the area before the 100 ms are up cancels the open, and the notch springs back.
3. **The open spring:** damping ratio 0.70, response 0.22 s (in the agent's `mxSpring` terms), with the height trailing the width by 60 ms. It overshoots by 4.6 % and is within half a point of the card's shape 327 ms after it starts, for the notch's 152 × 26 to a 420 × 144 card. So from first contact to a settled card takes about 430 ms. Today the open doesn't start until about 240 ms after the mouse reaches the edge, then grows for 500 ms.

**Closing:**

- The card stays 550 ms after the mouse has left both the card and the area (today 700 ms).
- It then folds back into the notch (or to nothing) with a 170 ms ease-out, the width trailing the height by 60 ms: 230 ms in all.
- It keeps its old size until the close ends (see Does a fixed panel with an animated clip work on this Mac?).
- Pointing at the area again during the close reopens it at once, from wherever it is.

**Prototype:** `agent/mac/prototype-island-opening/` (`run.sh` builds and opens it; `pick.json` holds this pick). It's committed on the local throwaway branch `prototype/island-opening`, which isn't pushed or merged. It also covered the blurred card and the 3-point top edge, which lost.
