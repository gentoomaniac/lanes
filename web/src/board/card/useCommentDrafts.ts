import { useState } from "react";
import type { Dispatch, SetStateAction } from "react";
import { api } from "../../api";
import { useFileUploads } from "../../components/useFileUploads";
import type { Attachment } from "../../types";

/**
 * The upload side of a comment box: files pasted, dropped or chosen go up as drafts of the card
 * (see "Comment files" in docs/design.md) and their references are put into the text. Saving the
 * comment sends `draftIds`. Every box has its own hook, so that one box never claims the uploads
 * of another.
 */
export function useCommentDrafts(cardId: string, setBody: Dispatch<SetStateAction<string>>) {
  const [drafts, setDrafts] = useState<Attachment[]>([]);
  const uploads = useFileUploads(setBody, async (file, onProgress) => {
    const draft = await api.upload<Attachment>(`/cards/${cardId}/attachments?draft=true`, file, onProgress);
    setDrafts((current) => [...current, draft]);
    return draft;
  });
  return {
    uploads,
    drafts,
    draftIds: drafts.map((draft) => draft.id),
    forget: (attachmentId: string) => setDrafts((current) => current.filter((draft) => draft.id !== attachmentId)),
    clear: () => setDrafts([]),
  };
}
