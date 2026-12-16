import type { SyntheticEvent } from "react";

const IMAGE_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];

/** The files the server serves: the ones a Markdown text may refer to as an image. */
const FILE_PATH = /^\/api\/(attachments|chat\/files)\/[0-9a-f-]{36}$/i;

/** What stands where a deleted file was: "Deleted image: shot.png". */
export function deletedFileLabel(contentType: string, filename: string): string {
  return `Deleted ${IMAGE_TYPES.includes(contentType) ? "image" : "file"}${filename ? `: ${filename}` : ""}`;
}

export function isStoredFilePath(path: string): boolean {
  return FILE_PATH.test(path);
}

/** Whether the file at a path answered 410, by path: the same image shows in many texts and re-renders. */
const isDeletedByPath = new Map<string, Promise<boolean>>();

function isFileDeleted(path: string): Promise<boolean> {
  let isDeleted = isDeletedByPath.get(path);
  if (!isDeleted) {
    isDeleted = fetch(path, { method: "HEAD" }).then(
      (response) => response.status === 410,
      () => false,
    );
    // A failed probe (offline) is asked again next time; a 410 is final, an id is never reused.
    void isDeleted.then((result) => result || isDeletedByPath.delete(path));
    isDeletedByPath.set(path, isDeleted);
  }
  return isDeleted;
}

/**
 * For the images of Markdown text (a description, a comment, a message): one whose file was
 * deleted answers 410, and is replaced by a placeholder with the name the text gave it, so the
 * text shows no broken image. Any other failure (offline, no access) is left alone.
 */
export async function replaceDeletedImage(event: SyntheticEvent<HTMLElement>): Promise<void> {
  const image = event.target;
  if (!(image instanceof HTMLImageElement)) return;
  const path = new URL(image.src, window.location.href).pathname;
  if (!isStoredFilePath(path)) return;
  if (!(await isFileDeleted(path))) return;
  const placeholder = document.createElement("span");
  placeholder.className = "deleted-file";
  placeholder.textContent = deletedFileLabel("image/png", image.alt);
  image.replaceWith(placeholder);
}
