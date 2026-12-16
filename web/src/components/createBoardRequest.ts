import type { Visibility } from "../types";

export interface CreateBoardForm {
  title: string;
  teamId: string | null;
  visibility: Visibility;
  background: string;
  /** The template board to copy; null makes a blank board. */
  templateId: string | null;
  keepDueDates: boolean;
}

/**
 * The body of POST /boards. A copy takes its background from the template and its title too when
 * left empty, so neither is sent unless the person chose them.
 */
export function createBoardRequest(form: CreateBoardForm): Record<string, unknown> {
  const body = { title: form.title.trim(), owner_team_id: form.teamId, visibility: form.visibility };
  if (form.templateId === null) return { ...body, background: form.background };
  return { ...body, template_id: form.templateId, keep_due_dates: form.keepDueDates };
}
