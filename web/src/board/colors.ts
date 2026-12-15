// Label and card cover colours are stored by name; unknown names are used as CSS colours.
export const PALETTE: Record<string, string> = {
  green: "#4bce97",
  yellow: "#f5cd47",
  orange: "#fea362",
  red: "#f87168",
  purple: "#9f8fef",
  blue: "#579dff",
  sky: "#6cc3e0",
  lime: "#94c748",
  pink: "#e774bb",
  gray: "#8590a2",
};

export function colorValue(color: string): string {
  return PALETTE[color] ?? color;
}
