# Login intro animation

Design for a short animation shown once when a member connects, before the
home screen. Built in `internal/tui/intro.go`; a test compares its last
frame with the art below, so change the two together. The moving version is the "Login intro" screen on
the design canvas: https://claude.ai/artifact/BuM7KStDb6LtRb1FiaA8Nk#artboard-Intro

It is the Forge Utah mark (a flame over a gear) lighting, then the name
heating in and cooling: FORGE to the flame red, UTAH to the gear gray.

## Final frame

79 columns by 15 rows, centered in the terminal. Characters are `█ ▀ ▄`,
spaces, and plain text.

```
        ▄█           ██████████  ██████████  ████████    ██████████  ██████████
       ▄█▀ █         ██          ██      ██  ██      ██  ██          ██
     ▄██▀ ▀▄         ████████    ██      ██  ████████    ██    ████  ████████
   ▄██▀  █▄▄         ██          ██      ██  ██    ██    ██      ██  ██
  ▄██▀    ▀██▄       ██          ██████████  ██      ██  ██████████  ██████████
  ███       ██▄
  ████     ▄███      ██      ██  ██████████  ██████████  ██      ██
▄▄ ▀██████████ ▄▄    ██      ██      ██      ██      ██  ██      ██
▄▀█▄ ▀▀███▀▀▀▄█▀▄    ██      ██      ██      ██████████  ██████████
 ▄▀▀███▄▄▄███▀▀▄     ██      ██      ██      ██      ██  ██      ██
    ▀ █▀█▀█ ▀        ██████████      ██      ██      ██  ██      ██

───────────────────────────────────────────────────────────────────────────────
Utah's community built for the builders.                   Share. Learn. Build.

✓ clint  ·  3 unread threads  ·  12 online                            forge-bbs
```

The mark is columns 0 to 16, then four blank columns, then the name: each
letter is 5 by 5 "pixels", a pixel is two columns (`██`), letters are two
columns apart. In the mark, rows 0 to 8 hold the flame and rows 7 to 10 the
gear; the two never share a cell. The name, the counts and the member's
handle on the last line are sample values.

## Colors

| Use | Hex |
| --- | --- |
| Background | `#0B0E13` |
| Flame and FORGE, at rest | `#C04058` |
| Gear and UTAH, at rest | `#A8A8A8` |
| Rule | `#C04058` |
| Tagline, counts | `#97A1B3` |
| "Share. Learn. Build." | `#FFFFFF` bold |
| Check mark and handle | `#4ADE80` |

Heat steps, applied to a whole row of the flame or a whole letter. Times are
seconds after that row or letter first appears:

| After | Flame rows, FORGE | UTAH |
| --- | --- | --- |
| 0.00 | `#FFFFFF` | `#FFFFFF` |
| 0.08 | `#FDE68A` | `#FDE68A` |
| 0.18 | `#FBBF24` | `#FBBF24` |
| 0.32 | `#F26B7A` | `#C8CFDB` |
| 0.50 | `#C04058` | `#A8A8A8` |

Gear rows appear in `#2E3645`, turn `#97A1B3` after 0.10 and `#A8A8A8` after
0.20.

## Timeline

Total 2.4 seconds. Nothing eases: every change is a jump, so it can be
drawn as frames. All times are multiples of 0.01s; a 25 frames a second tick
(0.04s) with times rounded to the nearest frame looks the same.

| Time | What appears |
| --- | --- |
| 0.10, 0.16, 0.22, 0.28 | Gear rows 10, 9, 8, 7 (bottom up). |
| 0.35 to 0.91 | Flame rows 8 up to 0, one every 0.07s, each running the heat steps. |
| 0.86 to 1.62 | Six sparks off the tip of the flame (below). |
| 0.95, 1.02, 1.09, 1.16, 1.23 | F, O, R, G, E, each running the heat steps. |
| 1.34, 1.41, 1.48, 1.55 | U, T, A, H, each running the heat steps. |
| 1.55 and 2.02 | Flicker: flame rows 0 to 3 go `#F26B7A` for 0.10s, each row 0.04s after the one above. |
| 1.80 to 1.92 | Rule draws left to right in four equal steps. |
| 1.92 | Tagline. |
| 2.00, 2.10, 2.20 | "Share." "Learn." "Build." |
| 2.30 | Status line. |
| 2.40 | Done: go to the home screen. |

Sparks: one character each, four frames 0.08s apart, moving by the given
step each frame, colored `#FFFFFF`, `#FBBF24`, `#F26B7A`, `#C04058`, then
gone. Column and row are relative to the top left of the mark; negative rows
are above it.

| Start | Column | Row | Step (columns, rows) | Character |
| --- | --- | --- | --- | --- |
| 0.86 | 8 | -1 | +1, -1 | `*` |
| 0.94 | 10 | -1 | +2, -1 | `.` |
| 1.02 | 7 | -1 | -1, -1 | `'` |
| 1.10 | 12 | 2 | +2, -1 | `*` |
| 1.20 | 9 | -2 | 0, -1 | `·` |
| 1.30 | 12 | 1 | +3, -1 | `.` |

## Behavior to build

- Any key skips straight to the home screen.
- Show it once per connection, after sign-in, not on the sign-in link screen.
- Under 79 columns or 17 rows, skip it. (An option: under 79 columns show
  the name without the mark, which needs 58.)
- Give members a way to turn it off, and skip it for non-interactive
  sessions.
- It should not delay loading: fetch the home screen's data while it plays.
