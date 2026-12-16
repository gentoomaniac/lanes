interface KeyEvent {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  isComposing: boolean;
  keyCode: number;
}

/**
 * Ctrl+Enter, or Cmd+Enter on macOS; never while an IME is composing text. Safari ends the
 * composition before the keydown that commits it, which then has isComposing false but keyCode 229.
 */
export function isSubmitShortcut(event: KeyEvent): boolean {
  return event.key === "Enter" && (event.ctrlKey || event.metaKey) && !event.isComposing && event.keyCode !== 229;
}

const platform =
  typeof navigator === "undefined" ? "" : ((navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform ?? navigator.platform);
const isMac = /Mac|iPhone|iPad/i.test(platform);

export const submitShortcutLabel = isMac ? "Cmd+Enter" : "Ctrl+Enter";

/** Tooltip for a button that the shortcut also triggers, e.g. "Save (Ctrl+Enter)". */
export function withSubmitShortcut(action: string): string {
  return `${action} (${submitShortcutLabel})`;
}

/**
 * onKeyDown handler for a multi-line field where Enter inserts a line break: Ctrl/Cmd+Enter
 * runs submit instead. Fields in a form pass `(event) => event.currentTarget.form?.requestSubmit()`.
 */
export function onSubmitShortcut<E extends { nativeEvent: KeyEvent; preventDefault: () => void }>(submit: (event: E) => void) {
  return (event: E) => {
    if (!isSubmitShortcut(event.nativeEvent)) return;
    event.preventDefault();
    submit(event);
  };
}
