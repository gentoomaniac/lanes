import { useState } from "react";
import { errorMessage } from "../api";
import { FormError } from "./FormError";

interface ComposerProps {
  /** Text of the button that opens the composer, e.g. "Add a card". */
  openLabel: string;
  placeholder: string;
  submitLabel: string;
  onSubmit: (text: string) => Promise<unknown>;
  className?: string;
  isMultiline?: boolean;
}

/**
 * "Add a card" style composer: Enter saves and keeps the composer open for the next entry,
 * Esc or the close button closes it.
 */
export function Composer({ openLabel, placeholder, submitLabel, onSubmit, className = "", isMultiline }: ComposerProps) {
  const [isOpen, setIsOpen] = useState(false);
  const [text, setText] = useState("");
  const [error, setError] = useState("");

  if (!isOpen) {
    return (
      <button className={`composer-open ${className}`} onClick={() => setIsOpen(true)}>
        + {openLabel}
      </button>
    );
  }

  const submit = async () => {
    const trimmed = text.trim();
    if (!trimmed) return;
    setText("");
    setError("");
    try {
      await onSubmit(trimmed);
    } catch (e) {
      setText(trimmed);
      setError(errorMessage(e));
    }
  };

  const Field = isMultiline ? "textarea" : "input";
  return (
    <form
      className={`composer ${className}`}
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <Field
        className="composer-input"
        autoFocus
        rows={3}
        placeholder={placeholder}
        aria-label={placeholder}
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && !event.shiftKey) {
            event.preventDefault();
            void submit();
          } else if (event.key === "Escape") {
            event.stopPropagation();
            setIsOpen(false);
          }
        }}
      />
      <FormError message={error} />
      <div className="composer-actions">
        <button type="submit" className="button primary">
          {submitLabel}
        </button>
        <button type="button" className="icon-button" aria-label="Close" onClick={() => setIsOpen(false)}>
          ✕
        </button>
      </div>
    </form>
  );
}
