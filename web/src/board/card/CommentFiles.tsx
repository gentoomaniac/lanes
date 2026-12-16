import { useRef } from "react";
import { deletedFileLabel } from "../../deletedFiles";
import { formatBytes } from "../../formatBytes";
import type { Attachment } from "../../types";
import { useLightbox } from "../../components/Lightbox";
import { isPlainClick } from "../../components/lightboxNav";
import { imageFiles, lightboxImagesOf } from "./CardAttachments";

interface CommentFilesProps {
  attachments: Attachment[];
  /** Offered to the comment's author. */
  onDelete?: (attachment: Attachment) => void;
}

/** The files of a comment: a thumbnail for an image, a chip for any other file. Both open or download like card attachments. */
export function CommentFiles({ attachments, onDelete }: CommentFilesProps) {
  const openImages = useLightbox();
  if (attachments.length === 0) return null;
  const images = imageFiles(attachments);
  return (
    <ul className="comment-files">
      {attachments.map((attachment) => {
        const url = `/api/attachments/${attachment.id}`;
        if (attachment.is_deleted) {
          return (
            <li key={attachment.id} className="comment-file">
              <span className="deleted-file">{deletedFileLabel(attachment.content_type, attachment.filename)}</span>
            </li>
          );
        }
        return (
          <li key={attachment.id} className="comment-file">
            {images.includes(attachment) ? (
              <a
                className="comment-file-thumb"
                href={url}
                download={attachment.filename}
                aria-label={`Open ${attachment.filename}`}
                title={attachment.filename}
                onClick={(event) => {
                  if (!isPlainClick(event)) return;
                  event.preventDefault();
                  openImages(lightboxImagesOf(images), images.indexOf(attachment));
                }}
              >
                <img src={url} alt="" loading="lazy" />
              </a>
            ) : (
              <a className="comment-file-chip" href={url} download={attachment.filename}>
                {attachment.filename} <span className="hint">{formatBytes(attachment.size_bytes)}</span>
              </a>
            )}
            {onDelete && (
              <button className="icon-button comment-file-delete" aria-label={`Delete ${attachment.filename}`} onClick={() => onDelete(attachment)}>
                ✕
              </button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** A button that opens the file chooser; the chosen files go to `onFiles`. */
export function AttachFilesButton({ label, onFiles }: { label: string; onFiles: (files: File[]) => void }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <button className="button" onClick={() => input.current?.click()}>
        Attach files
      </button>
      <input
        ref={input}
        type="file"
        multiple
        hidden
        aria-label={label}
        onChange={(event) => {
          onFiles(Array.from(event.target.files ?? []));
          event.target.value = "";
        }}
      />
    </>
  );
}

/**
 * Whether the comment text shows the file itself (an image or link the paste put there). Such
 * files are left out of the chip list under the body, so they are not shown twice.
 */
export function isShownInText(body: string, attachment: Attachment): boolean {
  return body.includes(`/api/attachments/${attachment.id}`);
}
