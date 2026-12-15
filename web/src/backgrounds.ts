import type { CSSProperties } from "react";

// A board background is stored as "color:<css colour>", "gradient:<preset name>" or "image:<photo id>"
// (a photo of the library of the board's owner).

export const COLOR_BACKGROUNDS = ["#0079bf", "#d29034", "#519839", "#b04632", "#89609e", "#cd5a91", "#4bbf6b", "#00aecc", "#838c91"];

export const GRADIENT_BACKGROUNDS: Record<string, string> = {
  ocean: "linear-gradient(135deg, #0c66e4, #13c2c2)",
  sunset: "linear-gradient(135deg, #f5576c, #f9a03f)",
  forest: "linear-gradient(135deg, #1f845a, #8bc34a)",
  berry: "linear-gradient(135deg, #8e44ad, #e0559f)",
  night: "linear-gradient(135deg, #1d2b64, #5b3b8c)",
  slate: "linear-gradient(135deg, #485563, #29323c)",
};

export const DEFAULT_BACKGROUND = `color:${COLOR_BACKGROUNDS[0]}`;

export function backgroundStyle(background: string): CSSProperties {
  const separator = background.indexOf(":");
  const kind = background.slice(0, separator);
  const value = background.slice(separator + 1);
  if (kind === "gradient" && GRADIENT_BACKGROUNDS[value]) return { background: GRADIENT_BACKGROUNDS[value] };
  if (kind === "image") return { background: `center / cover url(/api/background-photos/${value}) ${COLOR_BACKGROUNDS[0]}` };
  if (kind === "color") return { background: value };
  return { background: COLOR_BACKGROUNDS[0] };
}
