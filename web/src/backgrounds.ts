import type { CSSProperties } from "react";

// A board background is stored as "color:<css colour>", "gradient:<preset name>" or "image:<photo id>"
// (a photo of the library of the board's owner).

export const COLOR_BACKGROUNDS = ["#5c5878", "#0f766e", "#3f7d3a", "#b3402e", "#a1447f", "#a85d12", "#2b6a99", "#596273", "#262a36"];

export const GRADIENT_BACKGROUNDS: Record<string, string> = {
  ocean: "linear-gradient(135deg, #2b6a99, #14a3a3)",
  sunset: "linear-gradient(135deg, #f5576c, #f9a03f)",
  forest: "linear-gradient(135deg, #1f845a, #8bc34a)",
  berry: "linear-gradient(135deg, #7a3fb0, #d4509a)",
  night: "linear-gradient(135deg, #262a36, #5c5878)",
  slate: "linear-gradient(135deg, #4d4a5c, #2a2838)",
};

export const DEFAULT_BACKGROUND = `color:${COLOR_BACKGROUNDS[0]}`;

/** What a board shows behind it: its background, or nothing (the page's own) for people who hid backgrounds. */
export function boardBackgroundStyle(background: string, isShown: boolean): CSSProperties | undefined {
  return isShown ? backgroundStyle(background) : undefined;
}

export function backgroundStyle(background: string): CSSProperties {
  const separator = background.indexOf(":");
  const kind = background.slice(0, separator);
  const value = background.slice(separator + 1);
  if (kind === "gradient" && GRADIENT_BACKGROUNDS[value]) return { background: GRADIENT_BACKGROUNDS[value] };
  if (kind === "image") return { background: `center / cover url(/api/background-photos/${value}) ${COLOR_BACKGROUNDS[0]}` };
  if (kind === "color") return { background: value };
  return { background: COLOR_BACKGROUNDS[0] };
}
