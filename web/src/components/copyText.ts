/**
 * Puts the text on the clipboard and says whether that worked. navigator.clipboard only exists
 * on HTTPS (and localhost), and Lanes often runs on a LAN over HTTP, so without it, or when it
 * refuses, the text is selected in a field of its own and copied with execCommand.
 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through: the selection may still be allowed.
    }
  }
  return copyBySelection(text);
}

function copyBySelection(text: string): boolean {
  const field = document.createElement("textarea");
  field.value = text;
  field.readOnly = true;
  // Off screen, but not display:none, which cannot be selected.
  field.style.position = "fixed";
  field.style.opacity = "0";
  const previouslyFocused = document.activeElement as HTMLElement | null;
  // Next to the focused element, so that a dialog's focus handling does not reject the field.
  (previouslyFocused?.parentElement ?? document.body).append(field);
  field.select();
  // iOS ignores select() on its own.
  field.setSelectionRange(0, text.length);
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
    previouslyFocused?.focus?.();
  }
}
