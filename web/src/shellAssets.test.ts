// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { shellAssets } from "../shellAssets.ts";

test("the shell keeps the chunks of the app and leaves out the one that holds the QR library, whatever it is called", () => {
  const files = shellAssets({
    "assets/index-1.js": { type: "chunk", moduleIds: ["/app/web/src/main.tsx"] },
    "assets/emoji-2.js": { type: "chunk", moduleIds: ["/app/web/src/emoji/data.ts"] },
    "assets/whatever-3.js": { type: "chunk", moduleIds: ["/app/web/node_modules/qrcode-generator/dist/qrcode.mjs"] },
    "assets/index-4.css": { type: "asset" },
    "index.html": { type: "asset" },
  });
  assert.deepEqual(files, ["/assets/index-1.js", "/assets/emoji-2.js", "/assets/index-4.css"]);
});
