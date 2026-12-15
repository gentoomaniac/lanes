# Brand

The artwork is original, hand-written SVG in [docs/assets/](assets/). The app's own
colours are the CSS variables in `web/src/styles.css`; the artwork uses the same values.

## The mark

A rounded square with three lanes of different height and a card tilted into the middle
lane. It is built on a 64 x 64 grid (square radius 14, lanes 11 wide with radius 3, card
rotated 8 degrees). The lanes are the foreground colour at 50% opacity, the card is solid.

| File | Use |
|------|-----|
| `logo.svg`, `logo-dark.svg` | Mark alone: avatars, app icons, anywhere square |
| `wordmark.svg`, `wordmark-dark.svg` | Mark plus "Lanes" in one line |
| `banner.svg`, `banner-dark.svg` | README banner, 1280 x 400 |
| `social-preview.svg` / `.png` | GitHub social preview, 1280 x 640 (upload the PNG in the repository settings) |

The favicon is `web/public/favicon.svg` (a copy of `logo.svg`); the top bar draws the mark in
`web/src/components/Logo.tsx` with the theme variables `--primary` and `--logo-lane`.
The app icons (`icon-192.png`, `icon-512.png`, `icon-maskable-512.png`, `apple-touch-icon.png`)
in `web/public/` are rendered from `logo.svg` by `make icons`; rerun it when the mark changes.
Edit the SVGs by hand; if the mark changes, change all variants, the favicon and `Logo.tsx`.

## Colours

| Role | Light | Dark | CSS variable |
|------|-------|------|--------------|
| Brand blue | `#0c66e4` | `#579dff` | `--primary` |
| Brand blue, hover | `#0055cc` | `#85b8ff` | `--primary-hover` |
| Page background | `#f4f5f7` | `#1d2125` | `--bg` |
| Surface (cards) | `#ffffff` | `#22272b` | `--card-bg` |
| Text | `#172b4d` | `#c7d1db` | `--text` |
| Muted text | `#5e6c84` | `#8c9bab` | `--text-muted` |
| Border | `#dcdfe4` | `#3b444c` | `--border` |
| Success | `#1f845a` | `#4bce97` | `--success` |
| Warning | `#e2b203` | `#f5cd47` | `--warning` |
| Danger | `#c9372c` | `#f87168` | `--danger` |
| Offline pill background | `#fff1c2` | `#4a3a05` | `--offline-bg` |
| Offline pill text | `#7f5f01` | `#f5cd47` | `--offline-text` |

Blue is the only brand colour; use it for the primary action, links and the mark. Green,
yellow and red keep their meaning (done, due soon, overdue or destructive). Do not add a
second accent colour.

## Typography

The UI uses the system font stack. The artwork names `Inter, Segoe UI, Helvetica Neue, Arial`,
so the wordmark text depends on the viewer's fonts. For print or merchandise convert the text
to outlines first.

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
- Place it on busy photos or on a blue background (the square disappears).
- Use or imitate the logos of other kanban products.
