import { useState } from "react";
import { Markdown } from "../../components/Markdown";
import { onSubmitShortcut, withSubmitShortcut } from "../../components/submitShortcut";
import { useFileUploads } from "../../components/useFileUploads";
import type { UploadFile } from "../../components/useFileUploads";

interface CardDescriptionProps {
  description: string;
  canEdit: boolean;
  /** Stores a pasted or dropped file as an attachment of the card. */
  uploadFile: UploadFile;
  onSave: (description: string) => Promise<void>;
}

/** Rendered Markdown that opens an editor with Write and Preview tabs. */
export function CardDescription({ description, canEdit, uploadFile, onSave }: CardDescriptionProps) {
  const [draft, setDraft] = useState<string | null>(null);
  const [isPreview, setIsPreview] = useState(false);
  // An upload that ends after the editor was closed has no text to put its reference into.
  const uploads = useFileUploads((update) => setDraft((current) => (current === null ? null : typeof update === "function" ? update(current) : update)), uploadFile);

  if (draft === null) {
    if (!description) {
      return canEdit ? (
        <button className="description-placeholder" onClick={() => setDraft("")}>
          Add a more detailed description…
        </button>
      ) : (
        <p className="hint">No description.</p>
      );
    }
    return (
      <div className={canEdit ? "description-view editable" : "description-view"} onClick={canEdit ? () => setDraft(description) : undefined}>
        <Markdown source={description} />
      </div>
    );
  }

  const save = async () => {
    await onSave(draft);
    setDraft(null);
    setIsPreview(false);
  };

  const saveAfterUploads = uploads.afterUploads(() => void save());
  const submitOnShortcut = onSubmitShortcut(saveAfterUploads);
  return (
    <div className="stack">
      <div className="segmented">
        <button className={isPreview ? "" : "selected"} onClick={() => setIsPreview(false)}>
          Write
        </button>
        <button className={isPreview ? "selected" : ""} onClick={() => setIsPreview(true)}>
          Preview
        </button>
      </div>
      {isPreview ? (
        <div className="description-preview">{draft ? <Markdown source={draft} /> : <p className="hint">Nothing to preview.</p>}</div>
      ) : (
        <textarea
          aria-label="Description"
          rows={8}
          value={draft}
          autoFocus
          placeholder="Markdown is supported; paste or drop files to attach them"
          {...uploads.fieldProps}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={(event) => {
            submitOnShortcut(event);
            if (event.key === "Escape") {
              event.stopPropagation();
              setDraft(null);
            }
          }}
        />
      )}
      {uploads.status}
      <div className="row">
        <button className="button primary" title={withSubmitShortcut("Save")} onClick={saveAfterUploads}>
          Save
        </button>
        <button
          className="button"
          onClick={() => {
            setDraft(null);
            setIsPreview(false);
          }}
        >
          Cancel
        </button>
      </div>
    </div>
  );
}
