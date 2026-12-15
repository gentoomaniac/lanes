// Colour maths for the theme engine: sRGB hex colours, WCAG contrast and small helpers.

type Rgb = [number, number, number];

const HEX_COLOR = /^#[0-9a-f]{6}$/i;

export function isHexColor(value: string): boolean {
  return HEX_COLOR.test(value);
}

function toRgb(hex: string): Rgb {
  const value = parseInt(hex.slice(1), 16);
  return [(value >> 16) & 255, (value >> 8) & 255, value & 255];
}

function toHex([r, g, b]: Rgb): string {
  return "#" + [r, g, b].map((channel) => Math.round(Math.min(255, Math.max(0, channel))).toString(16).padStart(2, "0")).join("");
}

/** Relative luminance of a colour, 0 (black) to 1 (white), as defined by WCAG. */
export function luminance(hex: string): number {
  const [r, g, b] = toRgb(hex).map((channel) => {
    const unit = channel / 255;
    return unit <= 0.03928 ? unit / 12.92 : ((unit + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/** WCAG contrast ratio, 1 to 21. */
export function contrast(a: string, b: string): number {
  const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (light + 0.05) / (dark + 0.05);
}

/** The share of `amount` (0 to 1) of colour `over` mixed into `base`. */
export function mix(base: string, over: string, amount: number): string {
  const [a, b] = [toRgb(base), toRgb(over)];
  return toHex([0, 1, 2].map((i) => a[i] + (b[i] - a[i]) * amount) as Rgb);
}

export const BLACK = "#000000";
export const WHITE = "#ffffff";

/**
 * The text colour for a background: the nicer pair (`dark` or `light`) if it reaches 4.5:1, else
 * pure black or white, one of which always does.
 */
export function readableOn(background: string, dark = BLACK, light = WHITE): string {
  const preferred = contrast(background, dark) >= contrast(background, light) ? dark : light;
  if (contrast(background, preferred) >= 4.5) return preferred;
  return contrast(background, BLACK) >= contrast(background, WHITE) ? BLACK : WHITE;
}

/**
 * Moves `color` toward black or white (whichever direction `towardLight` names) until it reaches
 * `minimum` contrast on `background`. Returns the colour and whether it had to change.
 */
export function ensureContrast(color: string, background: string, minimum: number, towardLight: boolean): { color: string; isAdjusted: boolean } {
  let adjusted = color;
  for (let step = 1; step <= 20 && contrast(adjusted, background) < minimum; step++) {
    adjusted = mix(color, towardLight ? WHITE : BLACK, step / 20);
  }
  return { color: adjusted, isAdjusted: adjusted !== color };
}

/** Hue (0 to 360), saturation and lightness (0 to 1) of a colour. */
export function toHsl(hex: string): [number, number, number] {
  const [r, g, b] = toRgb(hex).map((channel) => channel / 255);
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const lightness = (max + min) / 2;
  if (max === min) return [0, 0, lightness];
  const delta = max - min;
  const saturation = delta / (1 - Math.abs(2 * lightness - 1));
  const hue = max === r ? ((g - b) / delta) % 6 : max === g ? (b - r) / delta + 2 : (r - g) / delta + 4;
  return [(hue * 60 + 360) % 360, saturation, lightness];
}

export function fromHsl(hue: number, saturation: number, lightness: number): string {
  const chroma = (1 - Math.abs(2 * lightness - 1)) * saturation;
  const second = chroma * (1 - Math.abs(((hue / 60) % 2) - 1));
  const offset = lightness - chroma / 2;
  const sector = Math.floor((((hue % 360) + 360) % 360) / 60);
  const [r, g, b] = [[chroma, second, 0], [second, chroma, 0], [0, chroma, second], [0, second, chroma], [second, 0, chroma], [chroma, 0, second]][sector];
  return toHex([(r + offset) * 255, (g + offset) * 255, (b + offset) * 255]);
}
