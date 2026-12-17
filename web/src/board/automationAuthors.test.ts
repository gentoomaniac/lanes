import assert from "node:assert/strict";
import { test } from "node:test";
import type { AutomationPerson } from "../types.ts";
import { personalAuthorsLine } from "./automationAuthors.ts";

const person = (id: string, name: string): AutomationPerson => ({ id, name, avatar_color: "", avatar_url: null, bot: false });

test("the line names the first saver, the last one only when it differs, and whose rights it runs with", () => {
  assert.equal(personalAuthorsLine(person("a", "Anna"), person("a", "Anna")), "Set up by Anna. It runs with Anna's rights.");
  assert.equal(personalAuthorsLine(person("a", "Anna"), person("b", "Ben")), "Set up by Anna, last changed by Ben. It runs with Ben's rights.");
});
