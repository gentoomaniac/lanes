import { useState } from "react";
import { extractLinkUrls } from "../linkPreviewUrls";
import { LinkPreviewPlaceholder, useShowsLinkPreviews } from "../LinkPreview";
import type { CardDetail } from "../../types";
import { Markdown } from "../../components/Markdown";
import { onSubmitShortcut, withSubmitShortcut } from "../../components/submitShortcut";
import { useFileUploads } from "../../components/useFileUploads";
import type { UploadFile } from "../../components/useFileUploads";

interface CardDescriptionProps {
  card: CardDetail;
  canEdit: boolean;
  /** Stores a pasted or dropped file as an attachment of the card. */
  uploadFile: UploadFile;
  /** Saves the description and the addresses whose previews were removed in the editor. */
  onSave: (description: string, dismissedLinks: string[]) => Promise<void>;
}

/** Rendered Markdown that opens an editor with Write and Preview tabs and a placeholder for each link preview to come. */
export function CardDescription({ card, canEdit, uploadFile, onSave }: CardDescriptionProps) {
  const { description } = card;
  const showsLinkPreviews = useShowsLinkPreviews();
  const [draft, setDraft] = useState<string | null>(null);
  const [isPreview, setIsPreview] = useState(false);
  // Addresses whose placeholder was crossed out; the card does not get a preview for them once saved.
  const [removedLinks, setRemovedLinks] = useState<string[]>([]);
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

  const closeEditor = () => {
    setDraft(null);
    setIsPreview(false);
    setRemovedLinks([]);
  };

  const save = async () => {
    await onSave(draft, removedLinks);
    closeEditor();
  };
  const linkPlaceholders = showsLinkPreviews ? extractLinkUrls(card.title, draft, [...card.dismissed_link_previews, ...removedLinks]) : [];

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
              closeEditor();
            }
          }}
        />
      )}
      {linkPlaceholders.length > 0 && (
        <div className="link-previews">
          {linkPlaceholders.map((url) => {
            const existing = card.link_previews.find((preview) => preview.url === url);
            return (
              <LinkPreviewPlaceholder
                key={url}
                url={url}
                title={existing?.title}
                status={existing ? existing.site_name : "Preview loads after saving"}
                onRemove={() => setRemovedLinks((current) => [...current, url])}
              />
            );
          })}
        </div>
      )}
      {uploads.status}
      <div className="row">
        <button className="button primary" title={withSubmitShortcut("Save")} onClick={saveAfterUploads}>
          Save
        </button>
        <button className="button" onClick={closeEditor}>
          Cancel
        </button>
      </div>
    </div>
  );
}
