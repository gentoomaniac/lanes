// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { qrMatrix, qrPath, recoveryCodesFile, recoveryNotice } from "./twoFactor.ts";

test("the notice about recovery codes warns from three left and is stronger at none", () => {
  assert.equal(recoveryNotice(9), "You used a recovery code. 9 are left.");
  assert.equal(recoveryNotice(3), "You used a recovery code. 3 are left. Make new ones.");
  assert.equal(recoveryNotice(1), "You used a recovery code. 1 is left. Make new ones.");
  assert.match(recoveryNotice(0), /no recovery codes left/);
});

test("the recovery file names the account and the day and lists the codes", () => {
  const text = recoveryCodesFile("ada@example.com", ["AAAA-BBBB-CCCC-DDDD", "EEEE-FFFF-GGGG-HHHH"], new Date("2026-12-18T12:00:00Z"));
  assert.match(text, /^Lanes recovery codes for ada@example.com\nMade on 2026-12-18\n/);
  assert.ok(text.includes("\nAAAA-BBBB-CCCC-DDDD\nEEEE-FFFF-GGGG-HHHH\n"));
});

test("the path of a QR code has one square per dark module", () => {
  assert.equal(qrPath([[true, false], [false, true]]), "M0,0h1v1h-1zM1,1h1v1h-1z");
  assert.equal(qrPath([[false]]), "");
});

test("the matrix of a known address is square with the finder patterns, and its path holds only its dark modules", async () => {
  const uri = "otpauth://totp/Lanes:ada%40example.com?secret=JBSWY3DPEHPK3PXP&issuer=Lanes&algorithm=SHA1&digits=6&period=30";
  const matrix = await qrMatrix(uri);
  const last = matrix.length - 1;
  assert.ok(matrix.length >= 21 && matrix.every((row) => row.length === matrix.length));
  // Each finder pattern is a 7x7 square with a dark corner, at three of the corners.
  assert.deepEqual([matrix[0][0], matrix[0][last], matrix[last][0]], [true, true, true]);
  const path = qrPath(matrix);
  assert.equal(path.split("M").length - 1, matrix.flat().filter(Boolean).length);
  assert.match(path, /^(M\d+,\d+h1v1h-1z)+$/, "nothing but squares goes into the SVG");
});
