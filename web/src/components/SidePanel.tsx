import { useEffect, useRef, type ReactNode } from "react";
import { Icon } from "./Icon";
import "./side-panel.css";

export interface SidePanelTab {
  id: string;
  label: string;
}

interface SidePanelProps {
  title: string;
  onClose: () => void;
  /** Shows a back arrow before the title, for a panel that was opened from another view. */
  onBack?: () => void;
  tabs?: SidePanelTab[];
  activeTab?: string;
  onTabChange?: (id: string) => void;
  children: ReactNode;
}

const FOCUSABLE = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

/**
 * A panel that slides over the right side of its positioned parent (the board), which stays
 * visible and usable: header with back arrow, title and close button, optional tabs, and a
 * scrolling body. Esc closes it unless a dialog or popover is open above it. Focus moves into
 * the panel when it opens and comes back to where it was when it closes; Tab wraps around inside
 * the panel only while focus is in it, so the board stays reachable with the mouse.
 */
export function SidePanel({ title, onClose, onBack, tabs, activeTab, onTabChange, children }: SidePanelProps) {
  const panel = useRef<HTMLElement>(null);

  useEffect(() => {
    const opener = document.activeElement;
    panel.current?.querySelector<HTMLElement>("[data-autofocus]")?.focus();
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const current = panel.current;
      if (!current) return;
      if (event.key === "Escape") {
        if (!event.defaultPrevented && !document.querySelector(".dialog, .popover")) onClose();
        return;
      }
      if (event.key !== "Tab" || !current.contains(document.activeElement)) return;
      const focusable = current.querySelectorAll<HTMLElement>(FOCUSABLE);
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  return (
    <aside ref={panel} className="side-panel" aria-label={title}>
      <header className="side-panel-header">
        {onBack && (
          <button className="icon-button" onClick={onBack} aria-label="Back">
            <Icon name="back" size={16} />
          </button>
        )}
        <h2 className="side-panel-title">{title}</h2>
        <button className="icon-button" onClick={onClose} aria-label="Close" data-autofocus={tabs ? undefined : ""}>
          <Icon name="close" size={16} />
        </button>
      </header>
      {tabs && (
        <div className="side-panel-tabs" role="tablist">
          {tabs.map((tab) => (
            <button
              key={tab.id}
              role="tab"
              aria-selected={tab.id === activeTab}
              className={`side-panel-tab ${tab.id === activeTab ? "active" : ""}`}
              data-autofocus={tab.id === activeTab ? "" : undefined}
              onClick={() => onTabChange?.(tab.id)}
            >
              {tab.label}
            </button>
          ))}
        </div>
      )}
      <div className="side-panel-body" role={tabs ? "tabpanel" : undefined}>
        {children}
      </div>
    </aside>
  );
}
