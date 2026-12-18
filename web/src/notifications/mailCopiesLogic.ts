// What the "Mail copies" block of the settings shows and does, decided apart from React so that it
// can be tested; see "Web Push and mail copies" in docs/design.md.

import type { NotificationSettings } from "./types";

/** The query parameter of the link in the confirmation mail. */
export const CONFIRM_PARAM = "confirm-mail";

/** The query parameter that says which switch the confirmation was asked for; the link of the summary has it. */
export const FOR_PARAM = "for";

/** The mail feature an address is confirmed for. */
export type ConfirmPurpose = "copies" | "summary";

/** A confirmation link without `for` is the mail copies' (the links mailed before the summary existed). */
export function confirmPurpose(forParam: string | null): ConfirmPurpose {
  return forParam === "summary" ? "summary" : "copies";
}

/** The change that turns on what the confirmation was for. */
export function turnOnPatch(purpose: ConfirmPurpose): Partial<NotificationSettings> {
  return purpose === "summary" ? { daily_summary: true } : { mail_notifications: true };
}

/** What the page says once the address is confirmed and the feature is on, or still off. */
export function confirmationNotice(purpose: ConfirmPurpose, isOn: boolean): string {
  if (purpose === "summary") return isOn ? "Your address is confirmed and the summary email is on." : "Your address is confirmed. Turn the summary email on below.";
  return isOn ? "Your address is confirmed and mail copies are on." : "Your address is confirmed. Turn mail copies on below.";
}

/** The delays between a notification and its mail the server accepts, in minutes. */
export const DIGEST_MINUTES = [5, 10, 30, 60];

export type MailCopyState =
  /** The server cannot send them: mail is not set up, or an admin turned them off. */
  | "unavailable"
  | "on"
  /** The mail server refused the address for good and the copies were turned off. */
  | "refused"
  /** Off, and turning them on first mails a confirmation link. */
  | "unconfirmed"
  | "off";

export function mailCopyState(settings: NotificationSettings): MailCopyState {
  if (!settings.mail_available) return "unavailable";
  if (settings.mail_notifications) return "on";
  if (settings.mail_refused) return "refused";
  return settings.mail_confirmed ? "off" : "unconfirmed";
}

/** The request that turns copies on answers 409 once it mailed the confirmation link instead. */
export function isConfirmationSent(error: unknown): boolean {
  return typeof error === "object" && error !== null && (error as { status?: unknown }).status === 409;
}

/** What the page can do after the link of the confirmation mail was opened. */
export interface ConfirmDeps {
  confirm(token: string): Promise<void>;
  turnOn(): Promise<NotificationSettings>;
}

export type ConfirmOutcome =
  /** The address is confirmed and the copies are on. */
  | { kind: "on"; settings: NotificationSettings }
  /** The address is confirmed; turning the copies on failed. */
  | { kind: "confirmed"; error: unknown }
  /** The link did not work. */
  | { kind: "failed"; error: unknown };

/** Confirms the address with the token of the link, then turns the copies on, as the person asked when they mailed it. */
export async function completeConfirmation(token: string, deps: ConfirmDeps): Promise<ConfirmOutcome> {
  try {
    await deps.confirm(token);
  } catch (error) {
    return { kind: "failed", error };
  }
  try {
    return { kind: "on", settings: await deps.turnOn() };
  } catch (error) {
    return { kind: "confirmed", error };
  }
}
