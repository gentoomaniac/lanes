import { useSession } from "../session";
import type { LinkPreview as LinkPreviewData } from "../types";

/** Whether this user wants to see link previews; a logged-out visitor of a world board does. */
export function useShowsLinkPreviews(): boolean {
  const { user } = useSession();
  return user?.show_link_previews !== false;
}

/**
 * A linked page: its picture, title and site. "compact" is for the card front (plain, the card
 * around it is the click target); "large" is for the card dialog (a link to the page, with the
 * description). The pictures come from our server, never from the linked site.
 */
export function LinkPreview({ cardId, preview, variant }: { cardId: string; preview: LinkPreviewData; variant: "compact" | "large" }) {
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
    <a className="link-preview large" href={preview.url} target="_blank" rel="noopener noreferrer">
      {content}
    </a>
  ) : (
    <div className="link-preview compact">{content}</div>
  );
}
