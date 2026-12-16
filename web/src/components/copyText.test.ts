import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { copyText } from "./copyText.ts";

const original = { navigator: Object.getOwnPropertyDescriptor(globalThis, "navigator"), document: Object.getOwnPropertyDescriptor(globalThis, "document") };

function stub(name: "navigator" | "document", value: unknown) {
  Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
}

/** A document whose temporary field records what was copied. */
function fakeDocument(result: boolean | "throws") {
  const copied: string[] = [];
  const field = { value: "", style: {} as Record<string, string>, readOnly: false, select() {}, setSelectionRange() {}, remove() {} };
  const document = {
    activeElement: null,
    body: { append() {} },
    createElement: () => field,
    execCommand: () => {
      if (result === "throws") throw new Error("not allowed");
      copied.push(field.value);
      return result;
    },
  };
  return { document, copied };
}

afterEach(() => {
  for (const [name, descriptor] of Object.entries(original)) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor);
    else delete (globalThis as Record<string, unknown>)[name];
  }
});

test("the clipboard API is used where it exists", async () => {
  const written: string[] = [];
  stub("navigator", { clipboard: { writeText: async (text: string) => void written.push(text) } });
  assert.equal(await copyText("secret"), true);
  assert.deepEqual(written, ["secret"]);
});

test("without the clipboard API (plain HTTP) the text is copied by selecting it", async () => {
  const { document, copied } = fakeDocument(true);
  stub("navigator", {});
  stub("document", document);
  assert.equal(await copyText("secret"), true);
  assert.deepEqual(copied, ["secret"]);
});

test("a refused clipboard API falls back to the selection", async () => {
  const { document, copied } = fakeDocument(true);
  stub("navigator", { clipboard: { writeText: async () => Promise.reject(new Error("denied")) } });
  stub("document", document);
  assert.equal(await copyText("secret"), true);
  assert.deepEqual(copied, ["secret"]);
});

test("a copy that does not work is reported", async () => {
  stub("navigator", {});
  stub("document", fakeDocument(false).document);
  assert.equal(await copyText("secret"), false);
  stub("document", fakeDocument("throws").document);
  assert.equal(await copyText("secret"), false);
});
