---
id: 11
title: Does the fixed panel and the edge watching hold on the external display?
labels: [wayfinder:task]
status: closed
assignee: claude
blocked_by: [07]
---

## Question

Does a fixed panel with an animated clip work on this Mac? was checked on the built-in display only. With the external display connected, recheck there: the blur and black fill following the animated clip, the click hand-off at the card's edge, and first contact on the invisible notch-sized area (every crossing, while another app is active and full screen), and moving from one display's Island to the other's with only one card open at a time. Also check a move between displays with different scale factors, if one is available. Throwaway spike, no product code; mouse driving needs the user's approval for the run.

## Resolution

Yes, with one fix: the invisible pill must never rest at zero size. Checked on macOS 27.2 with the built-in display (2×, 60 Hz, notch) and a BenQ GW2790 run through SwitchResX at 2× and 100 Hz. Both displays are 2×, so mixed scale factors still aren't checked. The spike was Swift, with the notch-style Island on every display and the picked timing; it's in the session scratchpad, not the repo.

**The fix: a see-through 1-point resting shape.** With the invisible pill resting at zero height, opening it on the BenQ showed no frames at first:

- Over four runs, the first frame came 170 to 263 ms late, or never, until the close forced a redraw.
- The same Island 200 points lower, the earlier spike's animation, and every close were all fine.
- Resting at 1 point tall with the clip and shadow fully transparent fixed it in three runs out of three: the first frame came 8 to 19 ms after the open, then 33 to 35 frames in the first 400 ms.

So the spec should rest the invisible pill as a 1-point, fully transparent shape and make it opaque when the open starts. Frames were counted with a ScreenCaptureKit recorder logging every frame the screen showed, after `screencapture -v` proved too slow on this display (about 14 fps) to judge.

**Motion on the BenQ.** Opens and closes ran at the display's 100 Hz, about 10 ms a frame. The built-in ran at 60 Hz, about 16.7 ms.

**Hover.** The invisible notch-sized area (180 × 30 points) got exactly one enter and one exit for every crossing: 28 with another app active, 17 with that app full screen on the BenQ (slow, fast, a single jump, and along the menu bar from the side). Each was handled within 0.15 ms of the event.

**Clicks:**

- While tucked away, a click where the card would be went to the app underneath. The card's tracking only switches clicks on while the card is open.
- With the card open, clicks in the middle and 2 points inside its edge went to the card, and a click 3 points outside went to the app underneath. Nothing was missed or doubled.

**Moving between displays.** With the card open on the built-in, pointing at the BenQ's area opened the BenQ card after the 100 ms rest. The built-in card started closing in the same millisecond, so one card was open at a time.

**Not checked:**

- Mixed scale factors (no 1× display to hand).
- The brush counter: in this run each first crossing opened the card, which then stayed open while later crossings passed over it.
- A click through the hover area onto a menu item, since nothing sits in the BenQ's menu bar centre (it was checked on the built-in in Does a fixed panel with an animated clip work on this Mac?).
