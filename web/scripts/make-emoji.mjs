// Writes the emoji list the app bundles (the picker and the server's validation use the same
// data) from the Unicode file emoji-test.txt:
//   node web/scripts/make-emoji.mjs path/to/emoji-test.txt
// Get the file from https://unicode.org/Public/emoji/latest/emoji-test.txt. Only fully-qualified
// emoji up to Emoji 15.1 are kept: newer ones show as empty boxes in many fonts.
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const MAX_EMOJI_VERSION = 15.1;
const source = process.argv[2];
if (!source) {
  console.error("usage: node web/scripts/make-emoji.mjs <emoji-test.txt>");
  process.exit(2);
}

const groups = [];
for (const line of readFileSync(source, "utf8").split("\n")) {
  const group = line.match(/^# group: (.+)$/);
  if (group) {
    if (group[1] !== "Component") groups.push({ group: group[1], emoji: [] });
    continue;
  }
  const entry = line.match(/^[0-9A-F ]+; fully-qualified\s+# (\S+) E(\d+\.\d+) (.+)$/);
  if (!entry || Number(entry[2]) > MAX_EMOJI_VERSION) continue;
  groups[groups.length - 1].emoji.push([entry[1], entry[3]]);
}

const json = JSON.stringify(groups.filter((group) => group.emoji.length > 0)) + "\n";
for (const target of ["../../pkg/emoji/emoji.json", "../src/emoji/emoji.json"]) {
  writeFileSync(fileURLToPath(new URL(target, import.meta.url)), json);
}
