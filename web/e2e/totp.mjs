// The code of an authenticator app (RFC 6238 on RFC 4226: HMAC-SHA1, 6 digits, 30 second steps),
// for the e2e scripts that log in to an account with two-step verification. Importing it checks
// the algorithm against the RFC 6238 test vectors, so a mistake here shows as that, not as a
// login that fails for no visible reason.
import { createHmac } from "node:crypto";

const BASE32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

/** The bytes of a base32 secret as the setup page shows it (spaces, hyphens and case do not matter). */
export function decodeSecret(text) {
  let bits = "";
  for (const char of text.toUpperCase().replace(/[\s-=]/g, "")) bits += BASE32.indexOf(char).toString(2).padStart(5, "0");
  const bytes = bits.match(/.{8}/g) ?? [];
  return Buffer.from(bytes.map((byte) => parseInt(byte, 2)));
}

/** The code for a secret (bytes) at a time in milliseconds. */
export function totpCode(secret, atMs = Date.now()) {
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(atMs / 30000)));
  const mac = createHmac("sha1", secret).update(counter).digest();
  const offset = mac[mac.length - 1] & 0x0f;
  return String(mac.readUInt32BE(offset) % 0x80000000 % 1_000_000).padStart(6, "0");
}

// RFC 6238, appendix B, SHA-1, cut to 6 digits.
const vectors = [
  [59, "287082"],
  [1111111109, "081804"],
  [1111111111, "050471"],
  [1234567890, "005924"],
  [2000000000, "279037"],
  [20000000000, "353130"],
];
for (const [seconds, expected] of vectors) {
  const code = totpCode(Buffer.from("12345678901234567890"), seconds * 1000);
  if (code !== expected) throw new Error(`totp.mjs: ${code} at ${seconds}s, the RFC says ${expected}`);
}
