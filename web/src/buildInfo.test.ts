import assert from "node:assert/strict";
import { test } from "node:test";
import { buildLabel, buildsDiffer } from "./buildInfo.ts";

test("a label names the version and the short commit", () => {
  assert.equal(buildLabel({ version: "0.8.0", commit: "a83309b1c2d3e4f5" }), "Lanes 0.8.0 (commit a83309b)");
  assert.equal(buildLabel({ version: "0.8.0", commit: "unknown" }), "Lanes 0.8.0");
});

test("a build without a version is a development build", () => {
  assert.equal(buildLabel({ version: "dev", commit: "unknown" }), "Lanes development build");
  assert.equal(buildLabel({ version: "", commit: "" }), "Lanes development build");
});

test("builds with the same commit match, whether it is short or full", () => {
  assert.equal(buildsDiffer({ version: "0.8.0", commit: "a83309b1c2d3e4f5" }, { version: "0.8.0", commit: "a83309b" }), false);
});

test("builds with different commits differ even when the versions are equal", () => {
  assert.equal(buildsDiffer({ version: "0.8.0", commit: "a83309b" }, { version: "0.8.0", commit: "9f397a9" }), true);
});

test("without both commits the versions decide", () => {
  assert.equal(buildsDiffer({ version: "0.8.0", commit: "a83309b" }, { version: "0.6.0", commit: "unknown" }), true);
  assert.equal(buildsDiffer({ version: "0.8.0", commit: "a83309b" }, { version: "0.8.0", commit: "unknown" }), false);
});

test("two development builds do not differ", () => {
  assert.equal(buildsDiffer({ version: "dev", commit: "unknown" }, { version: "dev", commit: "unknown" }), false);
});
