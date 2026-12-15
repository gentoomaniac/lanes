// Run with `npm test` (node's own test runner, which reads TypeScript). The contrast guard is
// swept over many greys and hues: whatever is chosen, text must stay readable.
import assert from "node:assert/strict";
import { test } from "node:test";
import { fromHsl } from "./colors.ts";
import { parseTheme, readabilityProblems, themeProblem, themeString, themeVariables, type ThemeSpec } from "./engine.ts";
import { PRESETS } from "./presets.ts";

const hex = (value: number) => "#" + value.toString(16).padStart(2, "0").repeat(3);
const GREYS = Array.from({ length: 64 }, (_, step) => hex(step * 4));
const PRIMARIES = ["#5c5878", "#ffff00", "#0000ff", "#ff0000", "#777777", "#00ffff"];
const TOPBARS = ["#ffffff", "#000000", "#777777", "#0079bf"];
const HUES = Array.from({ length: 12 }, (_, step) => fromHsl(step * 30, 0.7, 0.5));

function assertReadable(spec: ThemeSpec) {
  for (const isDark of [false, true]) {
    const { variables, problems } = themeVariables(spec, isDark);
    assert.deepEqual(problems, [], `${themeString(spec)} (${isDark ? "dark" : "light"})`);
    assert.deepEqual(readabilityProblems(variables), [], `${themeString(spec)} (${isDark ? "dark" : "light"})`);
  }
  assert.equal(themeProblem(spec), null);
}

test("every preset is readable without being adjusted", () => {
  for (const preset of PRESETS) {
    const spec: ThemeSpec = { kind: "preset", id: preset.id };
    assertReadable(spec);
    if (preset.id === "lanes") continue; // its values are the CSS in styles.css, only previewed here
    for (const isDark of [false, true]) assert.deepEqual(themeVariables(spec, isDark).warnings, [], `${preset.id} needed adjusting`);
  }
});

test("custom themes with any grey page stay readable, whatever primary and top bar", () => {
  for (const page of GREYS) {
    for (const primary of PRIMARIES) {
      for (const topbar of TOPBARS) assertReadable({ kind: "custom", primary, topbar, page });
    }
  }
});

test("custom themes with any hue as primary, top bar or page stay readable", () => {
  for (const primary of HUES) {
    for (const topbar of HUES) assertReadable({ kind: "custom", primary, topbar, page: null });
    for (const page of HUES) assertReadable({ kind: "custom", primary, topbar: "#0f3d4c", page });
  }
});

test("theme strings are parsed strictly", () => {
  assert.deepEqual(parseTheme(" Olleet "), { kind: "preset", id: "olleet" });
  assert.deepEqual(parseTheme("#5C5878,#FFFFFF"), { kind: "custom", primary: "#5c5878", topbar: "#ffffff", page: null });
  assert.deepEqual(parseTheme("#5c5878,#ffffff,#f3f4f6"), { kind: "custom", primary: "#5c5878", topbar: "#ffffff", page: "#f3f4f6" });
  for (const junk of ["", "nonsense", "javascript:alert(1)", "#12345,#ffffff", "#5c5878", "#5c5878, #ffffff", "#5c5878,#ffffff,#f3f4f6,#000000", "<script>", "#gggggg,#ffffff", "olleet,olleet"]) {
    assert.equal(parseTheme(junk), null, junk);
  }
});
