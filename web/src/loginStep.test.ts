// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { needsSecondStep } from "./loginStep.ts";
import type { User } from "./types.ts";

test("only the answer of the second step demand is told from a user", () => {
  assert.equal(needsSecondStep({ two_factor_required: true }), true);
  assert.equal(needsSecondStep({ id: "u1", email: "ada@example.com" } as User), false);
  // A flag that is not exactly true is no demand: it must not strand a login on the code page.
  assert.equal(needsSecondStep({ two_factor_required: false } as unknown as User), false);
  assert.equal(needsSecondStep({ two_factor_required: "true" } as unknown as User), false);
});
