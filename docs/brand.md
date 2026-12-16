# Brand

Lanes is a calm, self-hosted place to move work from left to right. The look is a muted slate violet on cool
gray (light) or deep graphite (dark): quiet and a little crafted, with none of the saturated
blue of the big kanban products. The artwork is original and hand-written SVG in
[docs/assets/](assets/); the colours are the CSS variables in `web/src/styles.css`, and the
artwork uses the same values.

## The mark

A rounded square with three lanes of different height and a labelled card tilted into the
middle lane. It is built on a 64 x 64 grid: square radius 14, lanes 11 wide with radius 3 at
`x` 11, 26.5 and 42, card 15 x 12 rotated 8 degrees around (32, 39), and a 6 x 2.4 label bar on
the card in the square's colour. The lanes are the foreground colour at 50% opacity, the card
is solid. The tilt says "work is moving", the label bar says "card" at sizes above 24 px.

| File | Use |
|------|-----|
| `logo.svg`, `logo-dark.svg` | Mark alone: avatars, app icons, anywhere square |
| `wordmark.svg`, `wordmark-dark.svg` | Mark plus "Lanes" in one line |
| `banner.svg`, `banner-dark.svg` | README banner, 1280 x 400 |
| `social-preview.svg` / `.png` | GitHub social preview, 1280 x 640 (upload the PNG in the repository settings) |
| `web/public/mail-logo.png` | The mark at 96 px for the emails (shown at 40 px); a copy in `pkg/mail/templates/mail-logo.png` is embedded in the mails |

The text in the wordmark, banner and social preview is outlined Inter (bold for the name, medium
and regular for the taglines), so the art looks the same without the font installed. The
favicon is `web/public/favicon.svg` (a copy of `logo.svg`); the top bar draws the mark in
`web/src/components/Logo.tsx` with the theme variables `--primary` and `--logo-lane`. Edit the
SVGs by hand; if the mark changes, change all variants, the favicon, `Logo.tsx`, the mail PNG
(`rsvg-convert -w 96 -h 96 docs/assets/logo.svg -o web/public/mail-logo.png`, then copy it to
`pkg/mail/templates/mail-logo.png`), the social
preview PNG and the app icons. The app icons (`icon-192.png`, `icon-512.png`,
`icon-maskable-512.png`, `apple-touch-icon.png`) in `web/public/` are rendered from `logo.svg` by
`make icons`; rerun it when the mark changes.

The login and register pages put the card on a faint board: `web/public/lanes-motif.svg`
(five lanes with cards) used as a CSS mask in `--primary` at 10% opacity. It is the one place
the lane motif is used as decoration; keep it that quiet.

## Colours

One brand colour, **Lane slate**, a gray-violet, on cool gray neutrals. Every pair below meets WCAG AA (4.5:1 for
text, 3:1 for large text and UI), checked for text on the page, on a list and on a card.

| Role | Light | Dark | CSS variable | Contrast |
|------|-------|------|--------------|----------|
| Lane slate (buttons, links, mark) | `#5c5878` | `#b3afd0` | `--primary` | white on it 6.7:1; on `--bg` 6.1:1 / 8.5:1 |
| Slate, hover | `#464263` | `#cbc8e2` | `--primary-hover` | 9.5:1 / 11.0:1 |
| Text on slate | `#ffffff` | `#15171c` | `--primary-text` | |
| Page background | `#f3f4f6` (cool gray) | `#15171c` (graphite) | `--bg` | |
| Surface, cards | `#ffffff` | `#23262e` | `--card-bg`, `--surface` (`#1e2128` dark) | |
| Lists | `#eaecef` | `#0e0f13` | `--list-bg` | |
| Text | `#1c1e26` | `#e4e6eb` | `--text` | 15.1:1 / 14.4:1 on `--bg` |
| Muted text | `#5d6270` | `#9ea3b0` | `--text-muted` | 5.5:1 / 7.1:1 on `--bg` |
| Border | `#d9dce2` | `#353944` | `--border` | |
| Focus ring | `#5c5878` | `#cbc8e2` | `--focus` | 2 px outline, 2 px offset |
| Success | `#17714b` | `#4bce97` | `--success` | 5.1:1 / 7.6:1 on lists and cards |
| Warning | `#e2b203` | `#f5cd47` | `--warning` | a fill, with dark text on it |
| Danger | `#b92d26` | `#f87168` | `--danger` | 5.1:1 / 5.4:1 on lists and cards |
| Offline pill background | `#fff1c2` | `#4a3a05` | `--offline-bg` |
| Offline pill text | `#7f5f01` | `#f5cd47` | `--offline-text` | 5.3:1 / 7.2:1 |

Slate is the only brand colour; use it for the primary action, links, focus and the mark. Green,
yellow and red keep their meaning (done, due soon, overdue or destructive) and are never used for
decoration. Do not add a second accent colour. The neutrals are cool grays with the faintest
violet cast, so the one colour in the interface is the brand's own.

Board backgrounds (`web/src/backgrounds.ts`) are a set of mid-dark colours that white text
reaches AA on: slate `#5c5878` (the default), teal `#0f766e`, green `#3f7d3a`, brick `#b3402e`,
orchid `#a1447f`, amber `#a85d12`, ocean `#2b6a99`, steel `#596273` and graphite `#262a36`, plus six
gradients. The board header darkens whatever is behind it by half, so its white text stays
readable on photos (3.9:1 on a pure white photo, far more on anything else).

## Themes

The slate violet on cool gray is the **default theme**, `lanes`. People can pick another in their
profile (docs/design.md, "Colour themes"); each theme is a light and a dark palette, and the app
keeps the text and buttons at AA whatever is chosen. The artwork always keeps the brand colours.

| Theme | Idea |
|-------|------|
| Lanes | The default: slate violet on cool gray. |
| Violet | The first Lanes look: saturated violet on warm paper. |
| Ollert | Classic kanban blue, for people coming from older boards. |
| Ocean | Deep teal with a cool sea-glass page. |
| Forest | Moss green and soft stone. |
| Ember | Burnt orange on warm sand. |
| High contrast | Black and white with strong colours, for the clearest reading. |

A custom theme is two or three colours (primary, top bar, optional page); the string, such as
`#0e7490,#0f3d4c`, can be copied, pasted and shared as a link.

Ollert is a colour scheme only (a saturated blue top bar and primary, light gray-blue page,
white cards); it is opt-in and carries no marks of any other product.

## Typography

**Inter** (variable, weights 100 to 900) by the Inter Project Authors, under the SIL Open Font
License 1.1; the licence is committed next to the font. Only the Latin subset ships, as
`web/public/fonts/inter-latin-wght-normal.woff2` (48 KB), loaded from the app's own origin, so
nothing is fetched from a CDN: this is a self-hosted, private app. The stack is
`"Inter", system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", sans-serif`, so other
scripts fall back to the system font. Sizes: 14 px body, 18 px for the wordmark in the top bar
and for dialog titles, 28 px for the wordmark on the login page; headings are 600 to 700.
The wordmark is Inter bold with a tracking of -0.02em.

Emails use no web font: they ask for Inter and fall back to the system sans-serif.

## Usage

- Clear space: at least half the mark's width on every side (one lane plus its gap is a good
  yardstick). The wordmark's gap between mark and text is a quarter of the mark's width.
- Minimum size: 16 px for the mark (the favicon size), 80 px wide for the wordmark.
- Use the light variants on light backgrounds and the dark variants on dark ones; in
  Markdown use `<picture>` with `prefers-color-scheme`.

Do:

- Keep the proportions; scale uniformly.
- Put the mark on the page background or a flat surface with enough contrast.

Don't:

- Recolour the mark, add gradients, outlines or shadows to it.
- Rotate or stretch it, or change the card's tilt.
- Place it on busy photos or on a slate background (the square disappears).
- Use or imitate the logos, colours or artwork of other kanban products.

## Voice

Lanes talks like a helpful colleague: short, plain, friendly.

- Say what happened or what to do, in as few words as will do. "Board archived." "Pick a name
  first." Not "The board has been successfully archived."
- Plain words over jargon: "people", "mail", "log in", "link". Say "archive" for what can be
  undone and "delete" only for what cannot.
- Sentence case everywhere: buttons, titles, menus. Verbs on buttons: "Create board", "Send
  invite". No exclamation marks, no emoji, no "Oops".
- Errors name the problem and, if there is one, the fix: "That link has expired. Ask for a new
  one." Never blame the person.
- Empty states say what goes there and how to start: "Nothing yet. Watch cards and boards to hear
  about changes to them."
- Warm, not cute: one friendly sentence is enough.

## Mails

Every mail is rendered by the layout in `pkg/mail/templates` (see "Email" in
[design.md](design.md)), as HTML with a plain text alternative. `make mail-preview` writes them
with sample data to `~/.cache/trello-work/mails/`.

- **Page:** the page gray (`#f3f4f6`), one white panel 560 px wide with a 1 px border and a
  4 px slate top edge. On phones the panel is the full width.
- **Header:** the mark (40 px PNG from the instance) and "Lanes" as bold text beside it. If the
  image is blocked the name still shows.
- **Body:** a 24 px heading, 16 px paragraphs in the text colour, then at most one slate button
  (white 16 px semibold text, radius 8). Below it the link is written out, and the small print
  (a deadline, "ignore this mail if it was not you") in muted text.
- **Footer:** why the person got the mail, and the instance address.
- **Dark:** `color-scheme: light dark` and `prefers-color-scheme` rules switch to the dark palette
  above (graphite page, darker panel, light slate button with dark text). Clients that invert
  colours on their own (the Gmail apps, Outlook) get a mail whose pairs hold up when inverted: the
  button and the mark keep their slate, text stays far above the contrast limit.
- **Voice:** as above. The plain text version says the same in the same order, wrapped at 72
  columns, with the link on a line of its own.
- **No** web fonts, scripts, tracking pixels or remote CSS. The only remote file is the mark.
