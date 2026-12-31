# New Year pictures (Cherry-made, `origin: cherry`)

The last original New Year countdown (December 2023) says "2024" in two pictures. These are Cherry's versions that say
"2027" (owner, 2026-12-31): the last digit is redrawn as a 7 in the original's colours, glow and dots; the first three
digits are the original's pixels. Each PNG says "Cherry-made" in its Source and Comment text.

| File | Replaces on the client (`files/animation/`) | Where it shows |
| --- | --- | --- |
| `billboard_2027.png` | `3rd_anniversary/new_2016.png` | LINE City billboard, status 0 and 2 |
| `firework_2027.png` | `firework_3rd_hny/2016.png` | the fireworks at midnight |

The animation overlay serves them (`economy.newYearOverlay`, `internal/assets/overlay.go`); the originals in the bucket
are never touched. A client gets them at its next app start. For another year, redraw both and change the names in
`newYearArt`; to go back to the originals, empty that list.
