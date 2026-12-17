import type { MyFile } from "../../types.ts";
import { teamPath } from "./sections.ts";

/** How far back the "clean up" button of the Storage page can reach, in days. */
export const CLEANUP_PRESET_DAYS = [30, 90, 365];

/** The source and id of a file name it for the API (DELETE /me/files/{source}/{id}). */
export const fileKey = (file: MyFile) => `${file.source}/${file.id}`;

export const KIND_LABELS: Record<MyFile["kind"], string> = {
  card: "Card attachment",
  comment: "Comment file",
  chat: "Chat file",
  board_photo: "Board photo",
  draft: "Unsent draft",
};

/** Where a file lives: what to call it, and where a click on it leads (a page, or a chat channel). */
export interface Place {
  label: string;
  path?: string;
  chatChannelId?: string;
}

/**
 * The place of a file, named only as far as the server named it: a place the user cannot read
 * any more comes without titles, and is shown as that and nothing more.
 */
export function placeOf(file: MyFile): Place {
  if (file.in_inbox) return { label: "In your inbox", path: "/inbox" };
  if (!file.is_readable) return { label: "A place you can no longer open" };
  if (file.card_id && file.board_id) return { label: `${file.board_title} › ${file.card_title}`, path: `/b/${file.board_id}/c/${file.card_id}` };
  if (file.channel_id) return { label: `Chat: ${file.channel_name}`, chatChannelId: file.channel_id };
  if (file.team_id) return { label: `Photos of ${file.team_name}`, path: teamPath(file.team_id) };
  return { label: "Your board photos" };
}

/** The files without the ones whose keys are given. */
export function withoutFiles(files: MyFile[], keys: ReadonlySet<string>): MyFile[] {
  return files.filter((file) => !keys.has(fileKey(file)));
}

/** The keys with `key` added when it is not in them, else taken out. */
export function toggled(keys: ReadonlySet<string>, key: string): Set<string> {
  const next = new Set(keys);
  if (!next.delete(key)) next.add(key);
  return next;
}

/** The time `days` days before `now`: files uploaded before it are the ones to clean up. */
export function cutoffDaysAgo(days: number, now: Date): Date {
  const cutoff = new Date(now);
  cutoff.setDate(cutoff.getDate() - days);
  return cutoff;
}

/** The end of the chosen day in local time, for a date picked in the form's date field ("2026-06-01"). */
export function cutoffAtEndOf(day: string): Date | null {
  const cutoff = new Date(`${day}T23:59:59.999`);
  return Number.isNaN(cutoff.getTime()) ? null : cutoff;
}
