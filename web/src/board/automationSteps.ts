/** A step of an automation as its run entry records it. */
export interface AutomationStep {
  kind: string;
  list_id?: string;
  label_id?: string;
  user_id?: string;
  days?: number;
  marker?: string;
  /** Missing in the entries of the runs before it existed; they went to the bottom. */
  placement?: "top" | "bottom";
  /** Why the step did not run. */
  skipped?: string;
}

/** What one step did, in the words of a sentence; the names are those of the step's list, label and person. */
export function describeAutomationStep(step: AutomationStep, listName: string, labelName: string, memberName: string): string {
  switch (step.kind) {
    case "move":
      return `moved the card to ${step.placement === "top" ? "the top of " : ""}"${listName}"`;
    case "copy":
      return `copied the card to ${step.placement === "top" ? "the top of " : ""}"${listName}"`;
    case "add_label":
      return `added the label "${labelName}"`;
    case "remove_label":
      return `removed the label "${labelName}"`;
    case "add_member":
      return `added ${memberName}`;
    case "set_due":
      return step.days === 0 ? "set the due date to now" : `set the due date to ${step.days} ${step.days === 1 ? "day" : "days"} from now`;
    case "clear_due":
      return "removed the due date";
    case "complete_due":
      return "completed the due date";
    case "archive":
      return "archived the card";
    case "set_marker":
      return `set the marker ${step.marker}`;
    case "clear_marker":
      return "removed the marker";
    default:
      return step.kind.replaceAll("_", " ");
  }
}
