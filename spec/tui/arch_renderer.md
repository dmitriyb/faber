# Renderer — frames, roles, the terminal bracket

## What it is

Our own renderer over `x/term`, chosen over a TUI framework because the
screens are fixed-column text with no widgets: a frame, a role table, a
terminal bracket, and a key decoder, about the size of the report code.

## The frame

A frame is `h` rows of at most `w` cells. A screen renders by filling rows
(`put`) — any row wider than the terminal is cut by visible width with its
colour codes kept balanced (a reset is appended whenever a code was
emitted). Output is one write: cursor home, every row padded to the width
and cleared to the end of line, rows joined with CR LF. The plain form
(codes stripped, trailing spaces trimmed) is what the golden tests pin.
Every glyph is one cell, so widths are counts of runes: text from a box
stays printable ASCII (`sanitize`), and the view's own glyphs come from the
glyph set, each chosen one cell wide.

## Glyph sets

The frame edges, the rules, the pane separator, the loop mark, the pointer,
the fold marks and the selection plate's ends are a glyph set, never
literals in a screen:

| glyph | unicode | ascii |
|---|---|---|
| rule, frame edge | `─` | `-` |
| separator, frame side | `│` | `|` |
| corners | `╭ ╮ ╰ ╯` | `+ + + +` |
| loop mark | `↺` | none |
| pointer | `▸` | `>` |
| fold closed / open | `▸` / `▾` | `>` / `v` |
| plate ends | `▐` `▌` | none |
| timeline bar, axis, window | `█` `─` `═` | `#` `-` `=` |

`faber watch --glyphs auto|unicode|ascii` (and bare `faber`) picks the set.
`auto` takes `ascii` when the locale (`LC_ALL`, else `LC_CTYPE`, else
`LANG`) does not name UTF-8; otherwise, when the terminal opens, the view
writes one `─` and asks for the cursor position (`ESC[6n`): a terminal that
moved two cells draws ambiguous-width glyphs wide (a CJK locale's setting),
and gets `ascii`. The answer comes back through the key reader, so nothing
waits on it: the view draws in `unicode` until it arrives, a terminal that
never answers keeps `unicode`, and a report after the first keypress is
not the probe's. Every
box glyph and both plate ends are East Asian width ambiguous or narrow, so
the probe is what makes `unicode` safe.

## The layout file

`layout.json`, embedded in the binary and parsed once, holds the data the
screens are drawn by: the glyph sets, the width tiers (two panes from 100
columns on the Run screen and from 80 on Home, full frames from 80, the
floor 40×16), the width under which a run id shows its tail, STEP's key
column and the flow's duration column, the tree's columns (lead, name and
its narrowest, status, duration), Home's left pane share with its bounds,
the left pane's share per
view, STEP's share of the column and when it grows, the footer's rows
before it folds to `? keys`, the narrowest column a text wraps in, and the
Run header's parts with the width each needs. A screen reads it; the code
holds the mechanisms. A file that does not check out stops the binary at
start, and the package's tests fail on it first.

## The role table

Colour is additive and carries no meaning alone: the plain frame reads the
same, but for the plate's ends — they belong to the plate, and without colour
there is no plate, so their cells are blank. Roles map to the 16 palette slots and nothing else — never 256-colour,
and a background only for the selection plate, itself a palette slot — so the
terminal theme owns every colour and a themed terminal (Tokyo Night,
Solarized, …) shows its own hues:

| role | slot | where |
|---|---|---|
| chrome | bold magenta | pane titles, footer key letters |
| identifiers | blue | run ids, step names, breadcrumbs |
| accent | blue | the frame the arrows page, the focused pane's title behind the pointer (`▸ STEP`) |
| status | green `ok`; bold red `FAIL`/`HALT`/`FAILED`; cyan `running`/`LIVE`; yellow `ready`/`WAIT`/`PAUSE`/`slow`; bright black `not needed`/`not reached`/`absent` | the status column, badges |
| tertiary | bright black | rules, hints, column headers, not-part-of-the-story |
| selection | bright black background | the plate under the selected row's own text, from the pointer to its last fact; tertiary text on it is lifted to white so it stays legible |

Values (durations, params, paths, output text) keep the default foreground.
Colour is on only when the CLI's probe allowed it (a terminal that is not
`TERM=dumb`, `NO_COLOR` unset, or `--color always`). Without colour the
plate is not drawn and the pointer alone marks the selection.

## Whole or nothing

A cell that does not fit its room is left out, never cut: a condition, a
value, a param, a note, a time, a key's hint. Only a name — an identifier,
still recognisable — ends in `~` when even it does not fit, and only after
every other concession of its row is made.

## The terminal bracket

On entry: raw mode on stdin (when it is a terminal), the alternate screen,
the cursor hidden. On every exit path: cursor shown, main screen, raw mode
restored — the deferred close runs before the quit command is printed, so
the command lands on the operator's normal screen. The size is read from
stdout at every frame, so a resize takes effect on the next redraw; off a
real file (tests) the bracket is a no-op with a fixed size.

## The key decoder

Bytes from stdin become keys: a rune, or a name for the sequences a
terminal sends — CSI `A`/`B`/`C`/`D` arrows, `5~`/`6~` page keys, CR/LF as
enter, a lone ESC as escape, and a cursor position report (`ESC [ row ;
col R`, the final byte checked, so a modified arrow such as `ESC[1;5C` is
never one) as the probe's answer — taken only before the first keypress.
F3 with a modifier sends the same shape (`ESC[1;5R`); pressed as the very
first key it would read as an answer, the one ambiguity left.
Nothing else is interpreted; mouse reporting is never enabled.

Requirements implemented: Theme-inheriting renderer.
