import type { AutomationPerson } from "../types.ts";

/** Who saved a rule or a clean-up, and whose rights it runs with (on a personal board, the last saver's). */
export function personalAuthorsLine(createdBy: AutomationPerson, updatedBy: AutomationPerson): string {
  const history = createdBy.id === updatedBy.id ? `Set up by ${createdBy.name}.` : `Set up by ${createdBy.name}, last changed by ${updatedBy.name}.`;
  return `${history} It runs with ${updatedBy.name}'s rights.`;
}
