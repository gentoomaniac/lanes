import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { createPortal } from "react-dom";

interface PopoverProps {
  /** Content of the trigger button. */
  button: ReactNode;
  buttonClassName?: string;
  buttonTitle?: string;
  /** Accessible name for when the content (initials, an icon) does not say what the button does. */
  buttonLabel?: string;
  /** Heading inside the panel. */
  title?: string;
  align?: "left" | "right";
  /** Set both to control the panel from outside, e.g. to open it with a shortcut. */
  isOpen?: boolean;
  onOpenChange?: (isOpen: boolean) => void;
  children: (close: () => void) => ReactNode;
}

const VIEWPORT_MARGIN_PX = 8;

/**
 * A button that opens a floating panel. The panel is fixed-positioned in a portal so that
 * scrolling or overflow-hidden ancestors (lists, dialogs) cannot clip it.
 */
export function Popover({ button, buttonClassName = "", buttonTitle, buttonLabel, title, align = "left", isOpen: controlledIsOpen, onOpenChange, children }: PopoverProps) {
  const [ownIsOpen, setOwnIsOpen] = useState(false);
  const isOpen = controlledIsOpen ?? ownIsOpen;
  const setIsOpen = onOpenChange ?? setOwnIsOpen;
  const [style, setStyle] = useState<CSSProperties>({ visibility: "hidden" });
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    if (!isOpen || !buttonRef.current || !panelRef.current) return;
    const anchor = buttonRef.current.getBoundingClientRect();
    const panel = panelRef.current.getBoundingClientRect();
    const preferredLeft = align === "right" ? anchor.right - panel.width : anchor.left;
    const left = Math.max(VIEWPORT_MARGIN_PX, Math.min(preferredLeft, window.innerWidth - panel.width - VIEWPORT_MARGIN_PX));
    setStyle({ left, top: anchor.bottom + 4, maxHeight: window.innerHeight - anchor.bottom - 2 * VIEWPORT_MARGIN_PX });
  }, [isOpen, align]);

  // The panel is hidden until positioned, and hidden elements cannot take focus (no autoFocus).
  const isPositioned = style.visibility !== "hidden";
  useEffect(() => {
    if (isOpen && isPositioned) panelRef.current?.querySelector<HTMLElement>("[data-autofocus]")?.focus();
  }, [isOpen, isPositioned]);

  // The panel's focused element disappears with it; focus goes back to the trigger unless the user clicked elsewhere.
  const wasOpen = useRef(false);
  useEffect(() => {
    if (wasOpen.current && !isOpen && document.activeElement === document.body) buttonRef.current?.focus();
    wasOpen.current = isOpen;
  }, [isOpen]);

  useEffect(() => {
    if (!isOpen) return;
    const closeOnOutsideClick = (event: MouseEvent) => {
      const target = event.target as Node;
      if (!panelRef.current?.contains(target) && !buttonRef.current?.contains(target)) setIsOpen(false);
    };
    // Capture phase, so that Esc closes only the popover and not the dialog below it.
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      setIsOpen(false);
    };
    document.addEventListener("mousedown", closeOnOutsideClick);
    window.addEventListener("keydown", closeOnEscape, true);
    return () => {
      document.removeEventListener("mousedown", closeOnOutsideClick);
      window.removeEventListener("keydown", closeOnEscape, true);
    };
  }, [isOpen, setIsOpen]);

  return (
    <>
      <button
        ref={buttonRef}
        className={buttonClassName}
        title={buttonTitle}
        aria-label={buttonLabel}
        aria-haspopup="true"
        aria-expanded={isOpen}
        onClick={() => {
          setStyle({ visibility: "hidden" });
          setIsOpen(!isOpen);
        }}
      >
        {button}
      </button>
      {isOpen &&
        createPortal(
          <div ref={panelRef} className="popover" style={style}>
            {title && <div className="popover-title">{title}</div>}
            {children(() => setIsOpen(false))}
          </div>,
          document.body,
        )}
    </>
  );
}
