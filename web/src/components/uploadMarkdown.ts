import type { Attachment } from "../types";

/** The Markdown that shows an uploaded file: an image inline, any other file as a link. */
export function attachmentMarkdown(attachment: Attachment): string {
  const name = attachment.filename.replace(/[[\]\\]/g, "\\$&");
  const link = `[${name}](/api/attachments/${attachment.id})`;
  return attachment.content_type.startsWith("image/") ? `!${link}` : link;
}

/**
 * Puts `replacement` where `placeholder` is in the text and says where a caret that was at
 * `caret` moves to, so that typing goes on where the user is. An empty replacement removes the
 * placeholder's line break too. A placeholder the user deleted meanwhile is simply not replaced.
 */
export function replacePlaceholder(text: string, placeholder: string, replacement: string, caret: number): { text: string; caret: number } {
  let start = text.indexOf(placeholder);
  if (start < 0) return { text, caret };
  let end = start + placeholder.length;
  if (replacement === "") {
    if (text[end] === "\n") end++;
    else if (start > 0 && text[start - 1] === "\n") start--;
  }
  const moved = caret >= end ? caret - (end - start) + replacement.length : caret > start ? start + replacement.length : caret;
  return { text: text.slice(0, start) + replacement + text.slice(end), caret: moved };
}
