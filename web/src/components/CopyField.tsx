import { useEffect, useState } from "react";
import { copyText } from "./copyText";

/** How long a button says "Copied" (or "Copy failed") before it offers to copy again. */
const FEEDBACK_MS = 2000;

interface CopyButtonProps {
  text: string;
  /** The button's text before copying, e.g. "Copy link". */
  label?: string;
  /** Told how a copy ended, for callers that explain a failure. */
  onCopied?: (isCopied: boolean) => void;
}

/** A button that copies `text` and tells the result in its own label. */
export function CopyButton({ text, label = "Copy", onCopied }: CopyButtonProps) {
  const [result, setResult] = useState<"copied" | "failed" | null>(null);

  useEffect(() => {
    if (!result) return;
    const timer = setTimeout(() => setResult(null), FEEDBACK_MS);
    return () => clearTimeout(timer);
  }, [result]);

  const copy = async () => {
    const isCopied = await copyText(text);
    setResult(isCopied ? "copied" : "failed");
    onCopied?.(isCopied);
  };

  return (
    <button type="button" className="button" onClick={() => void copy()}>
      {result === "copied" ? "Copied" : result === "failed" ? "Copy failed" : label}
    </button>
  );
}

/** A read-only field that selects its value on focus, with a button that copies it. */
export function CopyField({ value, ariaLabel, buttonLabel }: { value: string; ariaLabel: string; buttonLabel: string }) {
  return (
    <div className="row">
      <input readOnly aria-label={ariaLabel} value={value} onFocus={(e) => e.target.select()} />
      <CopyButton text={value} label={buttonLabel} />
    </div>
  );
}
