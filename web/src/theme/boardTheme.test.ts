import assert from "node:assert/strict";
import test from "node:test";
import { themeToShow, type ThemeChoices } from "./boardTheme.ts";
import { themeString } from "./engine.ts";

const choices: ThemeChoices = { previewTheme: null, boardColorTheme: "ocean", useBoardThemes: true, ownColorTheme: "ember", instanceColorTheme: "forest" };
const shown = (changes: Partial<ThemeChoices>) => themeString(themeToShow({ ...choices, ...changes }));

test("the board's theme wins over the user's own for people who use board themes", () => {
  assert.equal(shown({}), "ocean");
});

test("without the switch the user's own theme stays, then the instance's, then the built-in one", () => {
  assert.equal(shown({ useBoardThemes: false }), "ember");
  assert.equal(shown({ useBoardThemes: false, ownColorTheme: "" }), "forest");
  assert.equal(shown({ useBoardThemes: false, ownColorTheme: "", instanceColorTheme: "" }), "lanes");
});

test("a board without a theme, or no board at all, leaves the user's own theme", () => {
  assert.equal(shown({ boardColorTheme: "" }), "ember");
});

test("a board theme that is not valid is ignored", () => {
  assert.equal(shown({ boardColorTheme: "neon" }), "ember");
});

test("a preview wins over everything", () => {
  assert.equal(shown({ previewTheme: { kind: "preset", id: "violet" } }), "violet");
});
