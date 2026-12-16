import { useLayoutEffect, useRef, useState } from "react";
import type { ClipboardEvent, Dispatch, DragEvent, SetStateAction } from "react";
import { errorMessage } from "../api";
import type { Attachment } from "../types";
import { attachmentMarkdown, replacePlaceholder } from "./uploadMarkdown";

/** Uploads one file and resolves to the attachment the server made of it. */
export type UploadFile = (file: File, onProgress: (fraction: number) => void) => Promise<Attachment>;

interface PendingUpload {
  key: number;
  filename: string;
  /** 0 to 1 */
  progress: number;
}

/**
 * Files pasted or dropped into a Markdown text field (and chosen with `insertFiles`) are
 * uploaded, and a reference to each is put into the text: at the cursor while the upload runs as
 * a placeholder, which becomes the final reference when the file is stored and disappears when
 * the upload fails. Text pasted without files is left alone.
 *
 * The text is controlled, so a change made here resets the browser's undo history of the field;
 * the caret is put back where the user is.
 */
export function useFileUploads(setText: Dispatch<SetStateAction<string>>, uploadFile: UploadFile) {
  const [pending, setPending] = useState<PendingUpload[]>([]);
  const [error, setError] = useState("");
  const nextKey = useRef(0);
  const field = useRef<HTMLTextAreaElement>(null);
  // Where the caret goes once the text we changed is rendered (React moves it to the end).
  const caretAfterRender = useRef<number | null>(null);

  useLayoutEffect(() => {
    const textarea = field.current;
    if (caretAfterRender.current !== null && textarea && document.activeElement === textarea) {
      textarea.setSelectionRange(caretAfterRender.current, caretAfterRender.current);
    }
    caretAfterRender.current = null;
  });

  const upload = async (file: File, placeholder: string, key: number) => {
    const setProgress = (progress: number) => setPending((current) => current.map((upload) => (upload.key === key ? { ...upload, progress } : upload)));
    setPending((current) => [...current, { key, filename: file.name, progress: 0 }]);
    let replacement = "";
    try {
      replacement = attachmentMarkdown(await uploadFile(file, setProgress));
    } catch (e) {
      setError(`${file.name}: ${errorMessage(e)}`);
    } finally {
      setPending((current) => current.filter((upload) => upload.key !== key));
    }
    setText((current) => {
      const replaced = replacePlaceholder(current, placeholder, replacement, field.current?.selectionStart ?? current.length);
      caretAfterRender.current = replaced.caret;
      return replaced.text;
    });
  };

  /** Puts the placeholders of the files at `range` of the text (at its end without one) and uploads them. */
  const insertFiles = (files: File[], range?: { start: number; end: number }) => {
    setError("");
    const uploads = files.map((file) => {
      const key = nextKey.current++;
      return { file, key, placeholder: `![Uploading ${file.name}… (${key})]()` };
    });
    const inserted = uploads.map((item) => item.placeholder).join("\n");
    if (range) caretAfterRender.current = range.start + inserted.length;
    setText((current) => {
      if (range) return current.slice(0, range.start) + inserted + current.slice(range.end);
      return current + (current === "" || current.endsWith("\n") ? "" : "\n") + inserted;
    });
    uploads.forEach((item) => void upload(item.file, item.placeholder, item.key));
  };

  const fieldProps = {
    ref: field,
    onPaste: (event: ClipboardEvent<HTMLTextAreaElement>) => {
      const files = Array.from(event.clipboardData.files);
      // Copied cells and rich text come with a picture of themselves as well: the text wins.
      if (files.length === 0 || event.clipboardData.getData("text/plain")) return;
      event.preventDefault();
      insertFiles(files, { start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd });
    },
    // preventDefault allows the drop and tells the card dialog around the field, which would add
    // the files to the card, to leave them alone (it checks event.defaultPrevented).
    onDragOver: (event: DragEvent<HTMLTextAreaElement>) => {
      if (event.dataTransfer.types.includes("Files")) event.preventDefault();
    },
    onDrop: (event: DragEvent<HTMLTextAreaElement>) => {
      const files = Array.from(event.dataTransfer.files);
      if (files.length === 0) return;
      event.preventDefault();
      insertFiles(files, { start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd });
    },
  };

  /** Wraps a save so that it waits for the uploads: saving earlier would keep the placeholders. */
  const afterUploads = (save: () => void) => () => {
    if (pending.length > 0) {
      setError("Wait for the upload to finish, then save.");
      return;
    }
    save();
  };

  const status = (
    <>
      {pending.map((upload) => (
        <div key={upload.key} className="upload-status">
          <span className="hint">{upload.filename}</span>
          <progress value={upload.progress} max={1} aria-label={`Uploading ${upload.filename}`} />
        </div>
      ))}
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
    </>
  );

  return { fieldProps, insertFiles, afterUploads, status };
}
