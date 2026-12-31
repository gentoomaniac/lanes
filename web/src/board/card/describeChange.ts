import type { BoardView } from "../../types";
import { type AutomationStep, describeAutomationStep } from "../automationSteps.ts";
import { formatDateTime } from "../dates.ts";

/** The part of a card or board activity item that says what happened. */
interface RecordedChange {
  kind: string;
  user_id: string | null;
  data: Record<string, unknown> | null;
}

/**
 * Who a change nobody made is credited to: the automation of a list of a team board (an entry
 * with no user that names the list). Null for a change a person made.
 */
export function automationActorLabel(item: Pick<RecordedChange, "user_id" | "data">, view: Pick<BoardView, "lists"> | null): string | null {
  const listId = item.data?.automation_list_id;
  if (item.user_id !== null || typeof listId !== "string") return null;
  const title = view?.lists.find((list) => list.id === listId)?.title;
  return title ? `Automation (list «${title}»)` : "Automation";
}

/** Who set up the automation that made a change and who changed it last, as a team's run entry records them; null for any other entry. */
export function automationAuthorsMeta(item: Pick<RecordedChange, "user_id" | "data">): string | null {
  const setUpBy = item.data?.set_up_by as { name: string } | undefined;
  const changedBy = item.data?.changed_by as { name: string } | undefined;
  if (item.user_id !== null || !setUpBy || !changedBy) return null;
  return setUpBy.name === changedBy.name ? `set up by ${setUpBy.name}` : `set up by ${setUpBy.name}, last changed by ${changedBy.name}`;
}

/** What a move between boards could not take along, as the end of its sentence; empty when it lost nothing. */
function movedBoardLosses(data: RecordedChange["data"]): string {
  const names = (key: string) => ((data?.[key] ?? []) as { name?: string }[]).map((entry) => entry.name).filter(Boolean);
  const dropped = ((data?.links_dropped ?? []) as { name: string; ref?: string }[]).map((link) => (link.ref ? `${link.name} ${link.ref}` : link.name));
  const losses = [
    ["labels not carried over", names("labels_dropped")],
    ["removed from the card", [...names("members_removed"), ...names("watchers_removed")]],
    ["links not carried over", dropped],
  ] as const;
  const parts = losses.filter(([, list]) => list.length > 0).map(([what, list]) => `${what}: ${list.join(", ")}`);
  return parts.length > 0 ? ` (${parts.join("; ")})` : "";
}

/**
 * What a recorded change says after the name of whoever made it. `card` is how the sentence
 * refers to the card: "this card" in the card's own feed, "a card" on the board, which names
 * the card on a line of its own. The board's lists and members name what the change mentions;
 * without them (`null`) the sentence stays general.
 */
export function describeChange(item: RecordedChange, view: Pick<BoardView, "lists" | "members" | "labels"> | null, card = "this card"): string {
  const data = (item.data ?? {}) as Record<string, string | null>;
  // `fallback` is the title an entry kept for a list that may be gone.
  const listTitle = (listId: string | null, fallback?: string | null) => view?.lists.find((list) => list.id === listId)?.title ?? fallback ?? "another list";
  const memberName = (userId: string | null) => view?.members.find((member) => member.user_id === userId)?.name ?? "someone";
  const days = (count: unknown) => `${count} ${Number(count) === 1 ? "day" : "days"}`;
  // An entry of a team's automation has no user: its actor already says which list's automation it is.
  const byAutomation = data.automation_list_id && item.user_id !== null ? ` (automation of "${listTitle(data.automation_list_id)}")` : "";
  switch (item.kind) {
    // Without a board at hand (the lists across boards) the lists are not named.
    case "card_created": {
      const added = view ? `added ${card} to ${listTitle(data.list_id)}` : `added ${card}`;
      return data.template_id ? `${added} from a template` : added;
    }
    case "card_added_from_inbox":
      return view ? `added ${card} to ${listTitle(data.list_id)} from their inbox` : `added ${card} from their inbox`;
    case "board_created_from_template":
      return "created this board from a template";
    case "card_moved":
      return view ? `moved ${card} from ${listTitle(data.from_list_id)} to ${listTitle(data.to_list_id)}` : `moved ${card}`;
    case "card_moved_board": {
      const named = (side: string) => (data[`${side}_ref`] ? `${data[`${side}_ref`]} (${data[`${side}_board_title`]})` : data[`${side}_board_title`] || "another board");
      return `moved ${card} from ${named("from")} to ${named("to")}${movedBoardLosses(item.data)}`;
    }
    case "card_left_board": {
      const left = data.ref || card;
      return `moved ${left} to ${data.to_board_title || "another board"}`;
    }
    case "card_archived":
      return data.automation_list_id ? `archived ${card} (clean-up of "${listTitle(data.automation_list_id)}", after ${days(data.days)})` : `archived ${card}`;
    case "card_restored":
      return `restored ${card}`;
    case "card_due_changed":
      return data.to ? `set the due date to ${formatDateTime(data.to)}` : "removed the due date";
    case "card_description_changed":
      return "changed the description";
    case "checklist_item_done":
      return `completed "${data.text}"`;
    case "attachment_added":
      return `attached ${data.filename}`;
    case "card_member_added":
      return (data.user_id === item.user_id ? `joined ${card}` : `added ${memberName(data.user_id)} to ${card}`) + byAutomation;
    case "automation_ran": {
      if (!view) return "ran an automation";
      // The sweep's summary of a list's clean-up: no card and no steps.
      const cleanup = item.data?.cleanup as { days: number } | undefined;
      if (cleanup) {
        const archived = Number(item.data?.archived);
        return `ran the clean-up of "${listTitle(data.list_id)}": archived ${archived} ${archived === 1 ? "card that had" : "cards that had"} been in it for ${days(cleanup.days)}`;
      }
      const steps = (item.data?.steps ?? []) as AutomationStep[];
      const labelName = (labelId?: string) => view?.labels.find((label) => label.id === labelId)?.name ?? "a label";
      const stepText = (step: AutomationStep) => {
        const text = describeAutomationStep(step, listTitle(step.list_id ?? null), labelName(step.label_id), memberName(step.user_id ?? null));
        return step.skipped ? `${text} (skipped: ${step.skipped})` : text;
      };
      return `ran the automation of "${listTitle(data.list_id)}": ${steps.map(stepText).join(", ")}`;
    }
    case "comment_added":
      return `commented on ${card}`;
    case "list_created":
      return `added the list "${data.title}"`;
    // The lists of the log are named as the entry wrote them: the list may be renamed or gone.
    case "list_renamed":
      return `renamed the list "${data.from}" to "${data.to}"`;
    case "list_archived":
      return `archived the list "${data.title}"`;
    case "list_restored":
      return `restored the list "${data.title}"`;
    case "list_done_changed":
      return `${data.is_done ? "marked" : "unmarked"} the list "${data.title}" as a done list`;
    case "list_moved":
      return Number(data.to_index) === 0 ? `moved the list "${data.title}" to the first place` : `moved the list "${data.title}" to place ${Number(data.to_index) + 1}`;
    case "list_deleted": {
      const cards = Number(data.cards);
      if (cards === 0) return `deleted the empty list "${data.title}"`;
      return `deleted the list "${data.title}" with ${cards} ${cards === 1 ? "card" : "cards"}`;
    }
    case "board_member_added":
      return `added ${memberName(data.user_id)} to the board`;
    case "admin_joined":
      return "joined the board as an instance admin";
    case "admin_transferred":
      return "transferred the board as an instance admin";
    case "admin_visibility":
      return `changed the board's visibility from ${data.from} to ${data.to} as an instance admin`;
    case "board_imported":
      return "imported this board from Trello";
    case "board_renamed":
      return `renamed the board from "${data.from}" to "${data.to}"`;
    case "board_visibility_changed":
      return `changed the board's visibility from ${data.from} to ${data.to}`;
    case "board_activity_visibility_changed": {
      const switches = (key: string) => (item.data?.[key] ?? {}) as Record<string, boolean>;
      const [from, to] = [switches("from"), switches("to")];
      const roles = (isShownNow: boolean) => ["editors", "viewers", "readers"].filter((role) => from[role] !== to[role] && to[role] === isShownNow).join(" and ");
      const parts = [
        [roles(true), "now see it"],
        [roles(false), "no longer see it"],
      ]
        .filter(([who]) => who)
        .map(([who, what]) => `${who} ${what}`);
      return `changed who sees the board's activity: ${parts.join("; ")}`;
    }
    case "board_archived":
      return "archived the board";
    case "board_restored":
      return "restored the board";
    case "label_created":
      return data.name ? `created the label "${data.name}"` : `created a ${data.color} label without a name`;
    case "label_changed": {
      const [from, to] = [item.data?.from, item.data?.to] as { name?: string; color?: string }[];
      // The label may be deleted since: the entry kept the name it had then.
      const name = from.name ?? data.name ?? "";
      const label = name ? `the label "${name}"` : "a label without a name";
      const renamed = to.name !== undefined ? `renamed ${label} to "${to.name}"` : "";
      if (to.color === undefined) return renamed;
      if (renamed) return `${renamed} and changed its color from ${from.color} to ${to.color}`;
      return `changed the color of ${label} from ${from.color} to ${to.color}`;
    }
    case "label_deleted": {
      const cards = Number(data.cards);
      return cards > 0 ? `deleted the label "${data.name}", which was on ${cards} ${cards === 1 ? "card" : "cards"}` : `deleted the label "${data.name}"`;
    }
    case "board_member_removed":
      if (data.reason === "bot_retired") return `${memberName(data.user_id)} was removed from the board: the bot was deleted`;
      return data.left ? "left the board" : `removed ${memberName(data.user_id)} from the board`;
    case "board_member_role_changed":
      return `changed the role of ${memberName(data.user_id)} from ${data.from} to ${data.to}`;
    // A team is named by the log page, which asks for it; here it stays "a team".
    case "board_team_added":
      return `added a team to the board as ${data.role}`;
    case "board_team_role_changed":
      return `changed the role of a team on the board from ${data.from} to ${data.to}`;
    case "board_team_removed":
      return "removed a team from the board";
    case "board_theme_changed":
      return data.to ? "set the board's colour theme" : "removed the board's colour theme";
    case "board_slug_changed":
      return `renamed the board's slug to ${data.to}`;
    case "automation_changed":
      return `${data.removed ? "removed" : "changed"} the ${data.cleanup ? "clean-up" : "automation"} of "${listTitle(data.list_id, data.list_title)}"`;
    case "card_deleted":
      return `deleted the card "${data.title}"`;
    case "board_transferred":
      return "transferred the board";
    default:
      return item.kind.replaceAll("_", " ");
  }
}
