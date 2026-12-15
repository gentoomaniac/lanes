import { useState } from "react";

interface InlineEditProps {
  value: string;
  onSave: (value: string) => void;
  className?: string;
  /** Read-only text without edit affordance (viewers and visitors). */
  isReadOnly?: boolean;
  /** Wraps long text instead of scrolling it sideways (card titles, list titles). */
  isMultiline?: boolean;
  label: string;
  /** Shown instead of an empty value. */
  placeholder?: string;
  /** Lets the user save an empty value (descriptions); titles must not be empty. */
  isEmptyAllowed?: boolean;
}

/** Text that turns into an input on click. Enter or blur saves, Esc cancels. */
export function InlineEdit({ value, onSave, className = "", isReadOnly, isMultiline, label, placeholder, isEmptyAllowed }: InlineEditProps) {
  const [draft, setDraft] = useState<string | null>(null);

  const finish = (shouldSave: boolean) => {
    const trimmed = draft?.trim() ?? "";
    setDraft(null);
    if (shouldSave && (trimmed || isEmptyAllowed) && trimmed !== value) onSave(trimmed);
  };

  if (draft === null) {
    if (isReadOnly) return <span className={`inline-edit ${className}`}>{value || placeholder}</span>;
    return (
      <span className={`inline-edit editable ${className}`} role="button" tabIndex={0} title={`Edit ${label}`} onClick={() => setDraft(value)} onKeyDown={(event) => event.key === "Enter" && setDraft(value)}>
        {value || <span className="placeholder">{placeholder}</span>}
      </span>
    );
  }

  const Field = isMultiline ? "textarea" : "input";
  return (
    <Field
      className={`inline-input ${className}`}
      aria-label={label}
      value={draft}
      rows={1}
      autoFocus
      onFocus={(event) => event.target.select()}
      onChange={(event) => setDraft(event.target.value)}
      onBlur={() => finish(true)}
      onKeyDown={(event) => {
        if (event.key === "Enter") {
          event.preventDefault();
          finish(true);
        } else if (event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          finish(false);
        }
      }}
    />
  );
}
