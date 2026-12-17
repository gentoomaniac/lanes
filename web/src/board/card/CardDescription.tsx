import { useRef, useState, type Dispatch, type SetStateAction } from "react";
import { MessageBody } from "../../chat/MessageBody";
import { EditRefs } from "../../components/editRefs";
import { extractLinkUrls } from "../linkPreviewUrls";
import { LinkPreviewPlaceholder, useShowsLinkPreviews } from "../LinkPreview";
import type { CardDetail } from "../../types";
import { onSubmitShortcut, withSubmitShortcut } from "../../components/submitShortcut";
import { useCardTokenPicker } from "../../components/useCardTokenPicker";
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
  const { description, refs } = card;
  const showsLinkPreviews = useShowsLinkPreviews();
  const [draft, setDraft] = useState<string | null>(null);
  const [isPreview, setIsPreview] = useState(false);
  // Addresses whose placeholder was crossed out; the card does not get a preview for them once saved.
  const [removedLinks, setRemovedLinks] = useState<string[]>([]);
  // The references of the open edit, shown as #LT-42 in the text and stored as tokens.
  const editRefs = useRef(new EditRefs());
  const openEditor = () => {
    editRefs.current = new EditRefs();
    setDraft(editRefs.current.load(description, refs));
  };
  // An upload that ends after the editor was closed has no text to put its reference into.
  const setDraftText: Dispatch<SetStateAction<string>> = (update) =>
    setDraft((current) => (current === null ? null : typeof update === "function" ? update(current) : update));
  const uploads = useFileUploads(setDraftText, uploadFile);
  // A bare card number is looked up on a board, which an inbox is not.
  const tokens = useCardTokenPicker(setDraftText, card.board_kind === "inbox" ? "" : card.board_id, editRefs.current);

  if (draft === null) {
    if (!description) {
      return canEdit ? (
        <button className="description-placeholder" onClick={openEditor}>
          Add a more detailed description…
        </button>
      ) : (
        <p className="hint">No description.</p>
      );
    }
    return (
      // A click on a reference opens the card, which MessageBody has answered by then.
      <div className={canEdit ? "description-view editable" : "description-view"} onClick={canEdit ? (event) => !event.defaultPrevented && openEditor() : undefined}>
        <MessageBody body={description} refs={{ cards: refs, users: {} }} className="" />
      </div>
    );
  }

  const closeEditor = () => {
    setDraft(null);
    setIsPreview(false);
    setRemovedLinks([]);
  };

  const save = async () => {
    await onSave(editRefs.current.store(draft), removedLinks);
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
        <div className="description-preview">
          {draft ? <MessageBody body={editRefs.current.store(draft)} refs={{ cards: { ...refs, ...editRefs.current.cards() }, users: {} }} className="" /> : <p className="hint">Nothing to preview.</p>}
        </div>
      ) : (
        <textarea
          aria-label="Description"
          rows={8}
          value={draft}
          autoFocus
          placeholder="Markdown is supported; # links a card; paste or drop files to attach them"
          {...uploads.fieldProps}
          {...tokens.fieldProps}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={(event) => {
            if (tokens.handleKeyDown(event)) return;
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
      {!isPreview && tokens.picker}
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
