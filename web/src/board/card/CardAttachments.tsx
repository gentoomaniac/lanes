import { useRef, useState } from "react";
import { api } from "../../api";
import { useSession } from "../../session";
import type { Attachment, CardDetail } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { formatDateTime } from "../dates";
import { useConfirm } from "../../components/Confirm";

type SetCard = (update: (card: CardDetail) => CardDetail) => void;

interface Upload {
  key: number;
  filename: string;
  /** 0 to 1 */
  progress: number;
}

const IMAGE_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/** Uploads files to the card and tracks their progress; the dialog also feeds it dropped files. */
export function useAttachmentUploads(card: CardDetail | null, setCard: SetCard) {
  const attempt = useAttempt();
  const [uploads, setUploads] = useState<Upload[]>([]);
  const nextKey = useRef(0);

  const uploadFiles = (files: File[]) =>
    files.forEach((file) => {
      if (!card) return;
      const key = nextKey.current++;
      const setProgress = (progress: number) => setUploads((current) => current.map((upload) => (upload.key === key ? { ...upload, progress } : upload)));
      setUploads((current) => [...current, { key, filename: file.name, progress: 0 }]);
      void attempt(async () => {
        try {
          const created = await api.upload<Attachment>(`/cards/${card.id}/attachments`, file, setProgress);
          setCard((current) => ({ ...current, attachments: [...current.attachments, created] }));
        } finally {
          setUploads((current) => current.filter((upload) => upload.key !== key));
        }
      });
    });

  return { uploads, uploadFiles };
}

interface CardAttachmentsProps {
  card: CardDetail;
  setCard: SetCard;
  uploads: Upload[];
  onUpload: (files: File[]) => void;
  /** Makes the attachment the cover, or removes the cover when null. */
  onSetCover: (attachmentId: string | null) => void;
}

export function CardAttachments({ card, setCard, uploads, onUpload, onSetCover }: CardAttachmentsProps) {
  const { user } = useSession();
  const { canEdit, isAdmin } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const fileInput = useRef<HTMLInputElement>(null);

  const remove = (attachment: Attachment) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete attachment?",
        message: `"${attachment.filename}" is deleted from the card.`,
        confirmLabel: "Delete attachment",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/attachments/${attachment.id}`);
      setCard((current) => ({
        ...current,
        attachments: current.attachments.filter((existing) => existing.id !== attachment.id),
        cover_attachment_id: current.cover_attachment_id === attachment.id ? null : current.cover_attachment_id,
      }));
    });

  return (
    <>
      {canEdit && (
        <div className="row attachment-actions">
          <button className="button" onClick={() => fileInput.current?.click()}>
            Upload files
          </button>
          <span className="hint">or drop them anywhere on this card</span>
          <input
            ref={fileInput}
            type="file"
            multiple
            hidden
            aria-label="Upload attachments"
            onChange={(event) => {
              onUpload(Array.from(event.target.files ?? []));
              event.target.value = "";
            }}
          />
        </div>
      )}
      <ul className="attachment-list">
        {card.attachments.map((attachment) => {
          const url = `/api/attachments/${attachment.id}`;
          const isImage = IMAGE_TYPES.includes(attachment.content_type);
          const isCover = card.cover_attachment_id === attachment.id;
          return (
            <li key={attachment.id} className="attachment-row">
              <a className="attachment-thumb" href={url} download={attachment.filename} aria-label={`Download ${attachment.filename}`}>
                {isImage ? <img src={url} alt="" loading="lazy" /> : <span>{attachment.filename.split(".").pop()?.slice(0, 4)}</span>}
              </a>
              <div className="attachment-info">
                <a href={url} download={attachment.filename} className="attachment-name">
                  {attachment.filename}
                </a>
                <span className="hint">
                  {formatSize(attachment.size_bytes)} · {formatDateTime(attachment.created_at)}
                  {isCover && " · cover"}
                </span>
                {canEdit && (
                  <span className="attachment-buttons">
                    {isImage && (
                      <button className="button" onClick={() => onSetCover(isCover ? null : attachment.id)}>
                        {isCover ? "Remove cover" : "Make cover"}
                      </button>
                    )}
                    {(isAdmin || attachment.uploaded_by === user?.id) && (
                      <button className="button danger" onClick={() => void remove(attachment)}>
                        Delete
                      </button>
                    )}
                  </span>
                )}
              </div>
            </li>
          );
        })}
        {uploads.map((upload) => (
          <li key={upload.key} className="attachment-row">
            <div className="attachment-info">
              <span className="attachment-name">{upload.filename}</span>
              <progress value={upload.progress} max={1} aria-label={`Uploading ${upload.filename}`} />
            </div>
          </li>
        ))}
      </ul>
    </>
  );
}
