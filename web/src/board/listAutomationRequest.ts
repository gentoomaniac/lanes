// The kinds of action of a list automation and the body of the request that saves them; see
// "List automation" in docs/design.md. With the .ts extension on imports: the node test runner
// imports this file.
import type { AutomationAction, AutomationActionKind, AutomationRule } from "../types.ts";

/** The field of an action that a kind takes (the server refuses any other); null for no parameter. */
type Parameter = "list_id" | "label_id" | "user_id" | "days" | "marker" | null;

/** The kinds whose action also says where in the target list the card goes. */
const PLACED_KINDS: AutomationActionKind[] = ["move", "copy"];

/** The kinds in the order of the "Add action" menu, with the words the dialog uses. */
export const ACTION_KINDS: { kind: AutomationActionKind; title: string; parameter: Parameter }[] = [
  { kind: "move", title: "Move the card to", parameter: "list_id" },
  { kind: "copy", title: "Copy the card to", parameter: "list_id" },
  { kind: "add_label", title: "Add the label", parameter: "label_id" },
  { kind: "remove_label", title: "Remove the label", parameter: "label_id" },
  { kind: "add_member", title: "Add the member", parameter: "user_id" },
  { kind: "set_due", title: "Set the due date to", parameter: "days" },
  { kind: "clear_due", title: "Clear the due date", parameter: null },
  { kind: "complete_due", title: "Mark the due date complete", parameter: null },
  { kind: "archive", title: "Archive the card", parameter: null },
  { kind: "set_marker", title: "Set the marker", parameter: "marker" },
  { kind: "clear_marker", title: "Clear the marker", parameter: null },
];

const MAX_DAYS = 365;

function parameterOf(kind: AutomationActionKind): Parameter {
  return ACTION_KINDS.find((candidate) => candidate.kind === kind)?.parameter ?? null;
}

/** A new action of the kind, with its parameter empty (the dialog's pickers fill it). */
export function emptyAction(kind: AutomationActionKind): AutomationAction {
  if (PLACED_KINDS.includes(kind)) return { kind, placement: "bottom" };
  return parameterOf(kind) === "days" ? { kind, days: 1 } : { kind };
}

/** Whether the action has the parameter its kind needs. */
export function isComplete(action: AutomationAction): boolean {
  const parameter = parameterOf(action.kind);
  if (parameter === null) return true;
  if (parameter === "days") return Number.isInteger(action.days) && action.days! >= 0 && action.days! <= MAX_DAYS;
  return Boolean(action[parameter]);
}

/** The body of POST /lists/{id}/automations and PUT /automations/{id}: each action with the one field of its kind, and the placement of a move or copy. */
export function automationRequest(actions: AutomationAction[]): { actions: AutomationAction[] } {
  return {
    actions: actions.map((action) => {
      const parameter = parameterOf(action.kind);
      const request: AutomationAction = parameter === null ? { kind: action.kind } : { kind: action.kind, [parameter]: action[parameter] };
      if (PLACED_KINDS.includes(action.kind)) request.placement = action.placement ?? "bottom";
      return request;
    }),
  };
}

/** The body of PUT /lists/{id}/automations/order. */
export function automationOrderRequest(ruleIds: string[]): { rule_ids: string[] } {
  return { rule_ids: ruleIds };
}

/** What of the rules a live update has to change for the dialog to say that somebody else changed them. */
export function rulesSignature(rules: AutomationRule[]): string {
  return JSON.stringify(rules.map((rule) => [rule.id, rule.updated_by.id, rule.actions]));
}
