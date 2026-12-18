---
id: 09
title: Where can the notch-style Island go, if not the top centre?
labels: [wayfinder:grilling]
status: closed
assignee: claude
blocked_by: [04]
---

## Question

Today the Island can be dragged anywhere along the top or bottom edge of any display, and its position is saved (`IslandPos`). Now that it is notch-style (it is the notch, or an invisible notch-sized area at the top centre, and the card grows out of the top edge in black), does dragging stay? If it does: where can it go (other displays' top centre only, or anywhere on the top edge), what does it look like away from a real notch, and what happens to positions saved at the bottom edge or off-centre?

## Resolution

Every display gets the Island at its top centre, and it doesn't move on the Mac.

**Where it lives:**

- **Every display:** the notch on a display that has one, an invisible notch-sized area on the others.
- **One card at a time:** the card opens on the display you point at. Opening it on another display closes the first at once, skipping the 550 ms stay.
- **Display changes:** plugging displays in or out, rearranging them or changing resolution needs nothing saved; the Island follows on its own. A mirrored set counts as one display.

**No moving on the Mac:**

- **Dragging:** the only drag left on the card is a swipe up of 24 points or more, which tucks it away, as today. A drag in any other direction does nothing.
- **Saved positions:** the Mac ignores `island.pos` but never rewrites or clears it, so the Windows island, which keeps its bar and its dragging, still uses it.
- **Settings page:** the dashboard hides "Reset position" (`agent/web/ui/src/components/Settings.svelte`) when it's served by a Mac.

**Peeks, full screen and Reveal:**

- **Peeks:** a peek, and the compact pill when the card never hides, appears on the display the pointer is on.
- **Full screen:** it counts per display. A display covered by a full-screen app gets no peek and no hover area, and the others carry on. If the pointer is on that display when a peek is due, there is no peek anywhere, as today. Whether a notch display should still open in full screen stays on the map.
- **Reveal off:** no display reacts to hover, and the Island shows only for peeks.
