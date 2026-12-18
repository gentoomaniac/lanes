// The second step of a password login (see "Two-step verification" in docs/design.md).

import type { User } from "./types";

/** What POST /auth/login answers for an account with two-step on: 202, and no session yet. */
export interface TwoFactorRequired {
  two_factor_required: true;
}

/** What POST /auth/two-factor answers: the user, and how many recovery codes are left when one was used. */
export interface TwoFactorLoginAnswer extends User {
  recovery_codes_left?: number;
}

export function needsSecondStep(answer: User | TwoFactorRequired): answer is TwoFactorRequired {
  return "two_factor_required" in answer && answer.two_factor_required === true;
}

/** The server's name for an ended challenge (no, expired, spent or no longer needed): the password is needed again. */
export const SIGN_IN_AGAIN = "sign_in_again";
