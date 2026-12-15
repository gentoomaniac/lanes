import { useEffect, type ReactNode } from "react";

interface DialogProps {
  title: string;
  onClose: () => void;
  children: ReactNode;
  /** Extra class on the panel, e.g. for the large card dialog. */
  className?: string;
}

/** Modal with a backdrop; Esc and a click on the backdrop close it. */
export function Dialog({ title, onClose, children, className = "" }: DialogProps) {
  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) onClose();
    };
    window.addEventListener("keydown", closeOnEscape);
    return () => window.removeEventListener("keydown", closeOnEscape);
  }, [onClose]);

  return (
    <div
      className="backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <div className={`dialog ${className}`} role="dialog" aria-label={title}>
        {children}
      </div>
    </div>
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
