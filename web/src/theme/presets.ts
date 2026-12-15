// The colour themes everybody can pick (docs/brand.md, "Themes"). A palette is the small set of
// colours a theme chooses; engine.ts derives the rest. pkg/api/theme.go lists the same ids.

/** What a theme chooses for one mode (light or dark). */
export interface Palette {
  primary: string;
  primaryHover: string;
  /** Top bar background and its text. */
  topbar: string;
  topbarText: string;
  /** Page background, and the colour of dialogs and cards. */
  bg: string;
  surface: string;
  text: string;
  muted: string;
  border: string;
  focus: string;
}

export interface Preset {
  id: string;
  name: string;
  description: string;
  light: Palette;
  dark: Palette;
}

/** The id of the brand theme: what the CSS in styles.css defines and what nobody has to apply. */
export const DEFAULT_PRESET_ID = "lanes";

export const PRESETS: Preset[] = [
  {
    id: "lanes",
    name: "Lanes",
    description: "The default: slate violet on cool gray.",
    light: { primary: "#5c5878", primaryHover: "#464263", topbar: "#ffffff", topbarText: "#1c1e26", bg: "#f3f4f6", surface: "#ffffff", text: "#1c1e26", muted: "#5d6270", border: "#d9dce2", focus: "#5c5878" },
    dark: { primary: "#b3afd0", primaryHover: "#cbc8e2", topbar: "#15171c", topbarText: "#e4e6eb", bg: "#15171c", surface: "#1e2128", text: "#e4e6eb", muted: "#9ea3b0", border: "#353944", focus: "#cbc8e2" },
  },
  {
    id: "violet",
    name: "Violet",
    description: "The first Lanes look: saturated violet on warm paper.",
    light: { primary: "#5b3fd1", primaryHover: "#4a2fb8", topbar: "#ffffff", topbarText: "#1d1b26", bg: "#f6f5f2", surface: "#ffffff", text: "#1d1b26", muted: "#625e70", border: "#dedbd4", focus: "#5b3fd1" },
    dark: { primary: "#a995ff", primaryHover: "#c2b5ff", topbar: "#16141c", topbarText: "#e8e5f0", bg: "#16141c", surface: "#211e29", text: "#e8e5f0", muted: "#a29eb3", border: "#38344a", focus: "#c2b5ff" },
  },
  {
    id: "olleet",
    name: "Olleet",
    description: "Classic kanban blue, for people coming from older boards.",
    light: { primary: "#04609a", primaryHover: "#034e7c", topbar: "#0079bf", topbarText: "#ffffff", bg: "#e9eef4", surface: "#ffffff", text: "#172b4d", muted: "#4a5a73", border: "#cfd8e3", focus: "#04609a" },
    dark: { primary: "#5aaee6", primaryHover: "#85c4f0", topbar: "#0b4a73", topbarText: "#ffffff", bg: "#1b2430", surface: "#243040", text: "#d5e1ee", muted: "#9aabbe", border: "#35465a", focus: "#85c4f0" },
  },
  {
    id: "ocean",
    name: "Ocean",
    description: "Deep teal with a cool sea-glass page.",
    light: { primary: "#0c6982", primaryHover: "#0a566b", topbar: "#0f3d4c", topbarText: "#ffffff", bg: "#eef3f5", surface: "#ffffff", text: "#13262d", muted: "#4f656e", border: "#d3dee2", focus: "#0c6982" },
    dark: { primary: "#4fc3dc", primaryHover: "#7ed6ea", topbar: "#0a2a35", topbarText: "#e2f1f5", bg: "#0f1d23", surface: "#172a32", text: "#dcebef", muted: "#95adb5", border: "#28434d", focus: "#7ed6ea" },
  },
  {
    id: "forest",
    name: "Forest",
    description: "Moss green and soft stone.",
    light: { primary: "#2f6b4f", primaryHover: "#245640", topbar: "#1f3d2f", topbarText: "#ffffff", bg: "#f1f3ef", surface: "#ffffff", text: "#1b261f", muted: "#55645a", border: "#d8dfd6", focus: "#2f6b4f" },
    dark: { primary: "#7cc79d", primaryHover: "#a0d9b9", topbar: "#14241b", topbarText: "#e2efe7", bg: "#101a14", surface: "#18261d", text: "#dfeae3", muted: "#98ac9f", border: "#2b4034", focus: "#a0d9b9" },
  },
  {
    id: "ember",
    name: "Ember",
    description: "Burnt orange on warm sand.",
    light: { primary: "#a23f1c", primaryHover: "#853417", topbar: "#3a2118", topbarText: "#ffffff", bg: "#f6f1ec", surface: "#ffffff", text: "#2a1d17", muted: "#6a5a51", border: "#e3d9d0", focus: "#a23f1c" },
    dark: { primary: "#f0966b", primaryHover: "#f5b18f", topbar: "#26140e", topbarText: "#f3e6dd", bg: "#1a1210", surface: "#271b17", text: "#efe3db", muted: "#b09b8f", border: "#45322a", focus: "#f5b18f" },
  },
  {
    id: "contrast",
    name: "High contrast",
    description: "Black and white with strong colours, for the clearest reading.",
    light: { primary: "#0033aa", primaryHover: "#002580", topbar: "#000000", topbarText: "#ffffff", bg: "#ffffff", surface: "#ffffff", text: "#000000", muted: "#3a3a3a", border: "#6b6b6b", focus: "#0033aa" },
    dark: { primary: "#ffd400", primaryHover: "#ffe55c", topbar: "#000000", topbarText: "#ffffff", bg: "#000000", surface: "#0d0d0d", text: "#ffffff", muted: "#d9d9d9", border: "#8a8a8a", focus: "#ffd400" },
  },
];

export function findPreset(id: string): Preset | undefined {
  return PRESETS.find((preset) => preset.id === id);
}
