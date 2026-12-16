import { useRef, useState } from "react";
import { api } from "../../api";
import type { Attachment, CardDetail } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { formatDateTime } from "../dates";
import { useConfirm } from "../../components/Confirm";
import { deletedFileLabel } from "../../deletedFiles";
import { useLightbox } from "../../components/Lightbox";
import { isPlainClick, type LightboxImage } from "../../components/lightboxNav";

type SetCard = (update: (card: CardDetail) => CardDetail) => void;

interface Upload {
  key: number;
  filename: string;
  /** 0 to 1 */
  progress: number;
}

export const IMAGE_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];

/** The images among the files, for the overlay; the files are the ones that can be shown inline. */
export function imageFiles(attachments: Attachment[]): Attachment[] {
  return attachments.filter((attachment) => !attachment.is_deleted && IMAGE_TYPES.includes(attachment.content_type));
}

export const lightboxImagesOf = (images: Attachment[]): LightboxImage[] => images.map((image) => ({ url: `/api/attachments/${image.id}`, name: image.filename }));

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/**
 * Uploads files to the card and tracks their progress; the dialog also feeds it dropped files.
 * `uploadFile` is for the Markdown editors, which show their own progress.
 */
export function useAttachmentUploads(card: CardDetail | null, setCard: SetCard) {
  const attempt = useAttempt();
  const [uploads, setUploads] = useState<Upload[]>([]);
  const nextKey = useRef(0);

  const uploadFile = async (file: File, onProgress: (fraction: number) => void) => {
    const created = await api.upload<Attachment>(`/cards/${card?.id}/attachments`, file, onProgress);
    setCard((current) => ({ ...current, attachments: [...current.attachments, created] }));
    return created;
  };

  const uploadFiles = (files: File[]) =>
    files.forEach((file) => {
      if (!card) return;
      const key = nextKey.current++;
      const setProgress = (progress: number) => setUploads((current) => current.map((upload) => (upload.key === key ? { ...upload, progress } : upload)));
      setUploads((current) => [...current, { key, filename: file.name, progress: 0 }]);
      void attempt(async () => {
        try {
          await uploadFile(file, setProgress);
        } finally {
          setUploads((current) => current.filter((upload) => upload.key !== key));
        }
      });
    });

  return { uploads, uploadFiles, uploadFile };
}

interface CardAttachmentsProps {
  card: CardDetail;
  setCard: SetCard;
  uploads: Upload[];
  /** Opens the dialog's file chooser. */
  onChooseFiles: () => void;
  /** Makes the attachment the cover, or removes the cover when null. */
  onSetCover: (attachmentId: string | null) => void;
}

export function CardAttachments({ card, setCard, uploads, onChooseFiles, onSetCover }: CardAttachmentsProps) {
  const { canEdit } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const openImages = useLightbox();
  const images = imageFiles(card.attachments);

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
      // A file stays as a placeholder; deleting the placeholder removes it.
      const without = (files: Attachment[]) => files.filter((existing) => existing.id !== attachment.id);
      const asDeleted = (files: Attachment[]) => files.map((existing) => (existing.id === attachment.id ? { ...existing, is_deleted: true, size_bytes: 0 } : existing));
      setCard((current) => ({
        ...current,
        attachments: (attachment.is_deleted ? without : asDeleted)(current.attachments),
        cover_attachment_id: current.cover_attachment_id === attachment.id ? null : current.cover_attachment_id,
      }));
    });

  return (
    <>
      {canEdit && (
        <div className="row attachment-actions">
          <button className="button" onClick={onChooseFiles}>
            Upload files
          </button>
          <span className="hint">or drop them anywhere on this card</span>
        </div>
      )}
      <ul className="attachment-list">
        {card.attachments.map((attachment) => {
          const url = `/api/attachments/${attachment.id}`;
          const isImage = IMAGE_TYPES.includes(attachment.content_type);
          const isCover = card.cover_attachment_id === attachment.id;
          if (attachment.is_deleted) {
            return (
              <li key={attachment.id} className="attachment-row">
                <div className="attachment-info">
                  <span className="deleted-file">{deletedFileLabel(attachment.content_type, attachment.filename)}</span>
                  {canEdit && (
                    <span className="attachment-buttons">
                      <button className="button" onClick={() => void remove(attachment)}>
                        Remove
                      </button>
                    </span>
                  )}
                </div>
              </li>
            );
          }
          return (
            <li key={attachment.id} className="attachment-row">
              <a
                className="attachment-thumb"
                href={url}
                download={attachment.filename}
                aria-label={isImage ? `Open ${attachment.filename}` : `Download ${attachment.filename}`}
                onClick={(event) => {
                  if (!isImage || !isPlainClick(event)) return;
                  event.preventDefault();
                  openImages(lightboxImagesOf(images), images.indexOf(attachment));
                }}
              >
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
                    <button className="button danger" onClick={() => void remove(attachment)}>
                      Delete
                    </button>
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
