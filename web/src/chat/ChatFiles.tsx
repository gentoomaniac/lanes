import { deletedFileLabel } from "../deletedFiles";
import { formatBytes } from "../formatBytes";
import { Icon } from "../components/Icon";
import { useLightbox } from "../components/Lightbox";
import { isPlainClick } from "../components/lightboxNav";
import type { ChatFile } from "./types";

/** The types the server may show inline, which is also what can be a thumbnail. */
const IMAGE_TYPES = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);

export const MAX_FILES_PER_MESSAGE = 10;

/** An upload that is on its way; percent is 0 to 100. */
export interface UploadingFile {
  id: number;
  name: string;
  percent: number;
}

export const chatFileUrl = (file: ChatFile) => `/api/chat/files/${file.id}`;

/** The files of a message: images as thumbnails that open the full image, others as chips. */
export function MessageFiles({ files }: { files: ChatFile[] }) {
  const openImages = useLightbox();
  if (files.length === 0) return null;
  const images = files.filter((file) => !file.is_deleted && IMAGE_TYPES.has(file.content_type));
  return (
    <ul className="chat-files">
      {files.map((file) => (
        <li key={file.id}>
          {file.is_deleted ? (
            <span className="deleted-file">{deletedFileLabel(file.content_type, file.filename)}</span>
          ) : IMAGE_TYPES.has(file.content_type) ? (
            <a
              href={chatFileUrl(file)}
              target="_blank"
              rel="noopener noreferrer"
              title={file.filename}
              onClick={(event) => {
                if (!isPlainClick(event)) return;
                event.preventDefault();
                openImages(
                  images.map((image) => ({ url: chatFileUrl(image), name: image.filename })),
                  images.indexOf(file),
                );
              }}
            >
              <img className="chat-thumbnail" src={chatFileUrl(file)} alt={file.filename} loading="lazy" />
            </a>
          ) : (
            <a className="chat-file-chip" href={chatFileUrl(file)} download={file.filename}>
              <Icon name="attachment" />
              <span className="chat-file-name">{file.filename}</span>
              <span className="chat-file-size">{formatBytes(file.size_bytes)}</span>
            </a>
          )}
        </li>
      ))}
    </ul>
  );
}

/** The files a message is being composed with: each can be taken out again. */
export function ComposerFiles({ files, uploading, isLocked, onRemove }: { files: ChatFile[]; uploading: UploadingFile[]; isLocked: boolean; onRemove: (file: ChatFile) => void }) {
  if (files.length === 0 && uploading.length === 0) return null;
  return (
    <ul className="chat-files chat-composer-files">
      {files.map((file) => (
        <li key={file.id} className="chat-file-chip">
          {IMAGE_TYPES.has(file.content_type) ? <img className="chat-file-preview" src={chatFileUrl(file)} alt="" /> : <Icon name="attachment" />}
          <span className="chat-file-name">{file.filename}</span>
          <span className="chat-file-size">{formatBytes(file.size_bytes)}</span>
          <button type="button" className="icon-button" title={`Remove ${file.filename}`} aria-label={`Remove ${file.filename}`} disabled={isLocked} onClick={() => onRemove(file)}>
            <Icon name="close" />
          </button>
        </li>
      ))}
      {uploading.map((upload) => (
        <li key={upload.id} className="chat-file-chip is-uploading">
          <span className="chat-file-name">
            Uploading {upload.name} {upload.percent}%
          </span>
        </li>
      ))}
    </ul>
  );
}
