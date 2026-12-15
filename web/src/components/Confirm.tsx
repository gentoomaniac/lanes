import { createContext, useCallback, useContext, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Dialog } from "./Dialog";

export interface ConfirmOptions {
  title: string;
  message: ReactNode;
  confirmLabel: string;
  /** Red confirm button; focus starts on Cancel. */
  danger?: boolean;
  /** The user must type this text before the confirm button enables, e.g. a board title. */
  requireText?: string;
}

type Confirm = (options: ConfirmOptions) => Promise<boolean>;

const ConfirmContext = createContext<Confirm | null>(null);

/** Async replacement for window.confirm: `if (!(await confirm({...}))) return;`. */
export function useConfirm(): Confirm {
  const confirm = useContext(ConfirmContext);
  if (!confirm) throw new Error("useConfirm needs a ConfirmProvider");
  return confirm;
}

export function ConfirmProvider({ children }: { children: ReactNode }) {
  // `id` keys the dialog so a request that replaces another starts with fresh state.
  const [request, setRequest] = useState<{ id: number; options: ConfirmOptions } | null>(null);
  const resolvePending = useRef<((confirmed: boolean) => void) | null>(null);
  const trigger = useRef<Element | null>(null);
  const nextId = useRef(0);

  const confirm = useCallback<Confirm>((options) => {
    resolvePending.current?.(false);
    trigger.current = document.activeElement;
    return new Promise((resolve) => {
      resolvePending.current = resolve;
      setRequest({ id: nextId.current++, options });
    });
  }, []);

  // A caller must never hang: a provider that goes away cancels what is still open.
  useEffect(() => () => resolvePending.current?.(false), []);

  const answer = useCallback((confirmed: boolean) => {
    resolvePending.current?.(confirmed);
    resolvePending.current = null;
    setRequest(null);
    if (trigger.current instanceof HTMLElement) trigger.current.focus();
  }, []);

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      {request && <ConfirmDialog key={request.id} options={request.options} answer={answer} />}
    </ConfirmContext.Provider>
  );
}

function ConfirmDialog({ options, answer }: { options: ConfirmOptions; answer: (confirmed: boolean) => void }) {
  const { title, message, confirmLabel, danger, requireText } = options;
  const [typed, setTyped] = useState("");
  const confirmable = typed === (requireText ?? "");
  const cancelButton = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    // Capture phase and stopPropagation: when this opens over another dialog (board settings),
    // Escape must only cancel the confirmation, not close the dialog underneath as well.
    const cancelOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      answer(false);
    };
    window.addEventListener("keydown", cancelOnEscape, true);
    return () => window.removeEventListener("keydown", cancelOnEscape, true);
  }, [answer]);

  useEffect(() => {
    if (danger && !requireText) cancelButton.current?.focus();
  }, [danger, requireText]);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (confirmable) answer(true);
  };

  return (
    <Dialog title={title} onClose={() => answer(false)} role={danger ? "alertdialog" : "dialog"} className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>{title}</h2>
        <p>{message}</p>
        {requireText && (
          <label>
            <span>
              Type <strong>{requireText}</strong> to confirm
            </span>
            <input value={typed} onChange={(event) => setTyped(event.target.value)} autoFocus autoComplete="off" />
          </label>
        )}
        <div className="dialog-footer">
          <button type="button" className="button" ref={cancelButton} onClick={() => answer(false)}>
            Cancel
          </button>
          <button className={`button ${danger ? "danger-solid" : "primary"}`} disabled={!confirmable} autoFocus={!danger}>
            {confirmLabel}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
