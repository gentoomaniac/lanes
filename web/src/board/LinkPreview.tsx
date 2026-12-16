import { useSession } from "../session";
import type { LinkPreview as LinkPreviewData } from "../types";
import { useBoard } from "./BoardContext";

/**
 * Whether previews are drawn on this board: the board has them on and the user wants them (a
 * logged-out visitor of a world board does). The board's own answer lags behind after the switch
 * in this tab, which the server's events do not report back, so the board's flag is checked here.
 */
export function useShowsLinkPreviews(): boolean {
  const { user } = useSession();
  const { view } = useBoard();
  return view.board.link_previews_enabled && user?.show_link_previews !== false;
}

function RemoveButton({ onRemove }: { onRemove: () => void }) {
  return (
    <button type="button" className="icon-button link-preview-remove" aria-label="Remove link preview" title="Remove link preview" onClick={onRemove}>
      ✕
    </button>
  );
}

/**
 * A linked page: its picture, title and site. "compact" is for the card front (plain, the card
 * around it is the click target); "large" is for the card dialog (a link to the page, with the
 * description). The pictures come from our server, never from the linked site. Editors get a
 * cross (onRemove) on the large one.
 */
export function LinkPreview({
  cardId,
  preview,
  variant,
  onRemove,
}: {
  cardId: string;
  preview: LinkPreviewData;
  variant: "compact" | "large";
  onRemove?: () => void;
}) {
  const pictureUrl = (kind: "image" | "favicon") => `/api/cards/${cardId}/link-preview-image?kind=${kind}&url=${encodeURIComponent(preview.url)}`;
  const content = (
    <>
      {preview.has_image && <img className="link-preview-image" src={pictureUrl("image")} alt="" loading="lazy" draggable={false} />}
      <div className="link-preview-text">
        <div className="link-preview-title">{preview.title || preview.url}</div>
        {variant === "large" && preview.description && <div className="link-preview-description">{preview.description}</div>}
        <div className="link-preview-site">
          {preview.has_favicon && <img src={pictureUrl("favicon")} alt="" width={16} height={16} loading="lazy" draggable={false} />}
          <span>{preview.site_name}</span>
        </div>
      </div>
    </>
  );
  return variant === "large" ? (
    <div className="link-preview-frame">
      <a className="link-preview large" href={preview.url} target="_blank" rel="noopener noreferrer">
        {content}
      </a>
      {onRemove && <RemoveButton onRemove={onRemove} />}
    </div>
  ) : (
    <div className="link-preview compact">{content}</div>
  );
}

/** What stands in for a preview that is not fetched yet: the address and what it waits for. */
export function LinkPreviewPlaceholder({ url, title, status, onRemove }: { url: string; title?: string; status: string; onRemove?: () => void }) {
  return (
    <div className="link-preview-frame">
      <div className="link-preview large placeholder" aria-busy>
        <div className="link-preview-text">
          <div className="link-preview-title">{title || url}</div>
          <div className="link-preview-site">
            <span>{status}</span>
          </div>
        </div>
      </div>
      {onRemove && <RemoveButton onRemove={onRemove} />}
    </div>
  );
}
