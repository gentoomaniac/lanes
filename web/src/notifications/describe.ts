// With the .ts extension: the node test runner (policy.test.ts imports this file) needs it.
import { teamPath } from "../pages/settings/sections.ts";
import type { NotificationEntry } from "./types";

/** An entry as a sentence: the actor, then `action`, the bold `subject` and `suffix`. */
export interface Description {
  action: string;
  subject: string;
  suffix: string;
}

function quoted(value: unknown): string {
  return typeof value === "string" && value ? `“${value}”` : "";
}

/** Whether nobody made the change: the automation of a list of a team board (the entry names the list). */
export function isAutomationEntry(entry: NotificationEntry): boolean {
  return !entry.actor && typeof entry.data.automation_list_id === "string";
}

export function describe(entry: NotificationEntry): Description {
  const card = entry.card ? [entry.card.ref, entry.card.title].filter(Boolean).join(" ") : "a deleted card";
  const say = (action: string, subject: string, suffix = ""): Description => ({ action, subject, suffix });
  switch (entry.kind) {
    case "comment_added":
      return say(entry.reason === "mention" ? "mentioned you in a comment on" : "commented on", card);
    case "card_created":
      return say("added the card", card);
    case "card_added_from_inbox":
      return say("added from their inbox", card);
    case "list_created":
      return say("added the list", quoted(entry.data.title) || "a list");
    case "card_moved":
      return say("moved", card, `to ${entry.to_list?.title ?? "another list"}`);
    case "card_moved_board":
      return say("moved", card, `from ${typeof entry.data.from_ref === "string" && entry.data.from_ref ? entry.data.from_ref : "another board"}`);
    case "card_due_changed":
      return say("changed the due date of", card);
    case "card_description_changed":
      return say("edited the description of", card);
    case "checklist_item_done":
      return say(`completed ${quoted(entry.data.text) || "an item"} on`, card);
    case "attachment_added":
      return say(`attached ${typeof entry.data.filename === "string" ? entry.data.filename : "a file"} to`, card);
    case "card_archived":
      return say("archived", card);
    case "card_restored":
      return say("restored", card);
    case "card_member_added":
      return say("added you to", card);
    case "board_member_added":
      return say("added you to the board", entry.board?.title ?? "a board");
    case "team_member_added":
      if (entry.data.via === "groups") return say("You were added to the team", entry.team?.title ?? "a team", "through your sign-in groups");
      return say("added you to the team", entry.team?.title ?? "a team");
    case "chat_mentioned":
      return say("mentioned you in the chat of", entry.board?.title ?? entry.team?.title ?? "a channel", quoted(entry.data.excerpt));
    case "chat_message":
      return say("wrote in the chat of", entry.board?.title ?? entry.team?.title ?? "a channel", quoted(entry.data.excerpt));
    case "card_due_soon":
      return say("", card, "is due soon");
    default:
      return say("changed", card);
  }
}

/** Where clicking an entry leads, or null for a chat entry, which opens the chat. */
export function entryPath(entry: NotificationEntry): string | null {
  if (entry.kind === "chat_mentioned" || entry.kind === "chat_message") return null;
  if (entry.card && entry.board) return `/b/${entry.board.id}/c/${entry.card.id}`;
  if (entry.board) return `/b/${entry.board.id}`;
  if (entry.team) return teamPath(entry.team.id);
  return "/";
}
