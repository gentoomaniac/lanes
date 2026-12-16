import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { adjacentImage, swipeDirection, type LightboxImage } from "./lightboxNav";
import { Icon } from "./Icon";
import "./lightbox.css";

interface Opened {
  images: LightboxImage[];
  index: number;
}

type OpenImages = (images: LightboxImage[], index: number) => void;

const LightboxContext = createContext<OpenImages | null>(null);

/** Shows images in an overlay instead of leaving the page: `open(images, index)`; the arrows go through `images`. */
export function useLightbox(): OpenImages {
  const open = useContext(LightboxContext);
  if (!open) throw new Error("useLightbox needs a LightboxProvider");
  return open;
}

export function LightboxProvider({ children }: { children: ReactNode }) {
  const [opened, setOpened] = useState<Opened | null>(null);
  const open = useCallback<OpenImages>((images, index) => setOpened({ images, index }), []);
  return (
    <LightboxContext.Provider value={open}>
      {children}
      {opened && <Lightbox images={opened.images} startIndex={opened.index} onClose={() => setOpened(null)} />}
    </LightboxContext.Provider>
  );
}

/**
 * The overlay: a dark backdrop with the image fitted to the screen, a close button, a download
 * link and, with several images, previous and next (also the arrow keys and a swipe). Escape,
 * the backdrop and the close button close it; it hands focus back to what opened it. Escape is
 * taken in the capture phase, so a card dialog underneath stays open.
 */
function Lightbox({ images, startIndex, onClose }: { images: LightboxImage[]; startIndex: number; onClose: () => void }) {
  const [index, setIndex] = useState(startIndex);
  const closeButton = useRef<HTMLButtonElement>(null);
  const overlay = useRef<HTMLDivElement>(null);
  const swipeStartX = useRef<number | null>(null);
  const image = images[index];

  const go = useCallback((step: -1 | 1) => setIndex((current) => adjacentImage(current, step, images.length)), [images.length]);

  useEffect(() => {
    const opener = document.activeElement;
    closeButton.current?.focus();
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Tab") {
        // Tab cycles through the overlay's own buttons and links, never the page behind it.
        const controls = Array.from(overlay.current?.querySelectorAll<HTMLElement>("a[href], button") ?? []);
        if (controls.length === 0) return;
        const first = controls[0];
        const last = controls[controls.length - 1];
        const focused = document.activeElement;
        if (event.shiftKey && (focused === first || !overlay.current?.contains(focused))) last.focus();
        else if (!event.shiftKey && (focused === last || !overlay.current?.contains(focused))) first.focus();
        else return;
        event.preventDefault();
        return;
      }
      if (event.key === "Escape") onClose();
      else if (event.key === "ArrowLeft") go(-1);
      else if (event.key === "ArrowRight") go(1);
      else return;
      event.stopPropagation();
      event.preventDefault();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [go, onClose]);

  return createPortal(
    <div
      ref={overlay}
      className="lightbox"
      role="dialog"
      aria-modal="true"
      aria-label={image.name}
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
      onTouchStart={(event) => (swipeStartX.current = event.touches[0].clientX)}
      onTouchEnd={(event) => {
        if (swipeStartX.current === null) return;
        const direction = swipeDirection(event.changedTouches[0].clientX - swipeStartX.current);
        swipeStartX.current = null;
        if (direction && images.length > 1) go(direction);
      }}
    >
      <div className="lightbox-bar">
        <span className="lightbox-name">
          {image.name}
          {images.length > 1 && <span className="lightbox-count"> · {index + 1} / {images.length}</span>}
        </span>
        <a className="lightbox-button" href={image.url} download={image.name} aria-label={`Download ${image.name}`}>
          Download
        </a>
        <button ref={closeButton} className="lightbox-button" onClick={onClose} aria-label="Close">
          <Icon name="close" />
        </button>
      </div>
      <img className="lightbox-image" src={image.url} alt={image.name} />
      {images.length > 1 && (
        <>
          <button className="lightbox-button lightbox-previous" onClick={() => go(-1)} aria-label="Previous image">
            <Icon name="back" />
          </button>
          <button className="lightbox-button lightbox-next" onClick={() => go(1)} aria-label="Next image">
            <Icon name="back" />
          </button>
        </>
      )}
    </div>,
    document.body,
  );
}
