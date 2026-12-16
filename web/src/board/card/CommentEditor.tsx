import { useState } from "react";
import { api } from "../../api";
import { onSubmitShortcut, withSubmitShortcut } from "../../components/submitShortcut";
import type { ActivityItem, Attachment, Comment } from "../../types";
import { useAttempt } from "../BoardContext";
import { AttachFilesButton, CommentFiles } from "./CommentFiles";
import { useCommentDrafts } from "./useCommentDrafts";

interface CommentEditorProps {
  item: ActivityItem;
  cardId: string;
  onSaved: (updated: Comment) => void;
  onCancel: () => void;
  /** Deletes a file after asking, then calls `afterDelete`. */
  removeFile: (attachment: Attachment, afterDelete: () => void) => void;
  /** Called when a file of the comment itself was deleted. */
  onFileRemoved: (attachment: Attachment) => void;
}

/** The edit box of one comment. It is mounted per comment, so its text and uploads never leak into another edit. */
export function CommentEditor({ item, cardId, onSaved, onCancel, removeFile, onFileRemoved }: CommentEditorProps) {
  const attempt = useAttempt();
  const [body, setBody] = useState(item.body ?? "");
  const { uploads, drafts, draftIds, forget } = useCommentDrafts(cardId, setBody);

  const save = uploads.afterUploads(() => {
    if (!body.trim()) return;
    void attempt(async () => onSaved(await api.patch<Comment>(`/comments/${item.id}`, { body: body.trim(), attachment_ids: draftIds })));
  });

  return (
    <div className="stack">
      <textarea aria-label="Edit comment" rows={3} value={body} autoFocus onChange={(e) => setBody(e.target.value)} {...uploads.fieldProps} onKeyDown={onSubmitShortcut(save)} />
      {uploads.status}
      <CommentFiles
        attachments={[...(item.attachments ?? []).filter((file) => !file.is_deleted), ...drafts]}
        onDelete={(file) =>
          removeFile(file, () => {
            forget(file.id);
            onFileRemoved(file);
          })
        }
      />
      <div className="row">
        <button className="button primary" title={withSubmitShortcut("Save")} disabled={!body.trim()} onClick={save}>
          Save
        </button>
        <AttachFilesButton label="Attach files to the comment" onFiles={(files) => uploads.insertFiles(files)} />
        <button className="button" onClick={onCancel}>
          Cancel
        </button>
      </div>
    </div>
  );
}
