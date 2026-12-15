import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";

interface DialogProps {
  title: string;
  onClose: () => void;
  children: ReactNode;
  /** Extra class on the panel, e.g. for the large card dialog. */
  className?: string;
  /** "alertdialog" for confirming destructive actions. */
  role?: "dialog" | "alertdialog";
}

/**
 * Modal with a backdrop; Esc and a click on the backdrop close it. Rendered into <body>,
 * because an ancestor with backdrop-filter (the board header) would become the containing
 * block of the fixed backdrop.
 */
export function Dialog({ title, onClose, children, className = "", role = "dialog" }: DialogProps) {
  const panel = useRef<HTMLDivElement>(null);

  // Closing hands focus back to whatever opened the dialog.
  useEffect(() => {
    const opener = document.activeElement;
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);

  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) onClose();
    };
    window.addEventListener("keydown", closeOnEscape);
    return () => window.removeEventListener("keydown", closeOnEscape);
  }, [onClose]);

  // Tab cycles within the topmost dialog instead of reaching the page behind it.
  useEffect(() => {
    const trapTab = (event: KeyboardEvent) => {
      const current = panel.current;
      if (event.key !== "Tab" || !current) return;
      const dialogs = document.querySelectorAll(".dialog");
      if (dialogs[dialogs.length - 1] !== current) return;
      const focusable = current.querySelectorAll<HTMLElement>('a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])');
      if (focusable.length === 0) return;
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      const focused = document.activeElement;
      if (event.shiftKey && (focused === first || !current.contains(focused))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (focused === last || !current.contains(focused))) {
        event.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", trapTab);
    return () => window.removeEventListener("keydown", trapTab);
  }, []);

  return createPortal(
    <div
      className="backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <div ref={panel} className={`dialog ${className}`} role={role} aria-modal="true" aria-label={title}>
        {children}
      </div>
    </div>,
    document.body,
  );
}

export function DialogHeader({ title, onClose }: { title: string; onClose: () => void }) {
  return (
    <div className="dialog-header">
      <h2>{title}</h2>
      <button className="icon-button" onClick={onClose} aria-label="Close">
        ✕
      </button>
    </div>
  );
}
