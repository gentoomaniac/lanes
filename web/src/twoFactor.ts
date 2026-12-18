// What the two-step verification pages show and make, decided apart from React so that it can be
// tested; see "Two-step verification" in docs/design.md.

export interface TwoFactorStatus {
  enabled: boolean;
  enabled_at: string | null;
  recovery_codes_left: number;
  /** False for an account that signs in only through a provider: two-step only guards a password added later. */
  has_password: boolean;
}

export interface TwoFactorSetup {
  /** The shared secret in base32, in groups of four. */
  secret: string;
  otpauth_uri: string;
}

/** Up to this many recovery codes left, the security page and the login after a recovery code say to make new ones. */
export const RECOVERY_WARNING_AT = 3;

/** What a login with a recovery code, or the security page, tells about the codes that are left. */
export function recoveryNotice(left: number): string {
  if (left === 0) return "You have no recovery codes left. If you lose your authenticator you cannot sign in without an admin.";
  const remaining = `${left} ${left === 1 ? "is" : "are"} left.`;
  return `You used a recovery code. ${remaining}${left <= RECOVERY_WARNING_AT ? " Make new ones." : ""}`;
}

/** The text file of the recovery codes: whose they are, when they were made, and how to treat them. */
export function recoveryCodesFile(email: string, codes: string[], madeAt: Date): string {
  return [
    `Lanes recovery codes for ${email}`,
    `Made on ${madeAt.toISOString().slice(0, 10)}`,
    "",
    "Each code works once, in place of the code of your authenticator app.",
    "Keep them somewhere safe. Making new codes ends these.",
    "",
    ...codes,
    "",
  ].join("\n");
}

/** The squares of a QR code as one SVG path: a unit square for every dark module. */
export function qrPath(matrix: boolean[][]): string {
  const squares: string[] = [];
  matrix.forEach((row, y) =>
    row.forEach((isDark, x) => {
      if (isDark) squares.push(`M${x},${y}h1v1h-1z`);
    }),
  );
  return squares.join("");
}

/** The modules of the QR code of the text, from the library: the code is drawn by our own SVG, never by the library's markup. */
export async function qrMatrix(text: string): Promise<boolean[][]> {
  // Loaded only when a setup dialog opens, so it is in neither the main bundle nor the offline shell.
  const { default: qrcode } = await import("qrcode-generator");
  const code = qrcode(0, "M");
  code.addData(text);
  code.make();
  const count = code.getModuleCount();
  return Array.from({ length: count }, (_, row) => Array.from({ length: count }, (_, col) => code.isDark(row, col)));
}
