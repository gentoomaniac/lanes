export interface LightboxImage {
  url: string;
  name: string;
}

/** A click that should open the overlay: the primary button without a modifier, which would open a new tab or save the file. */
export function isPlainClick(event: { button: number; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; altKey: boolean }): boolean {
  return event.button === 0 && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey;
}

/** The index one step on from `index` in a row of `count` images, wrapping around. */
export function adjacentImage(index: number, step: -1 | 1, count: number): number {
  return (index + step + count) % count;
}

/** How far a finger has to move sideways for a swipe, in pixels. */
const SWIPE_DISTANCE_PX = 50;

/** The image a horizontal movement of `deltaX` pixels leads to: swiping left shows the next one. */
export function swipeDirection(deltaX: number): -1 | 1 | null {
  if (deltaX <= -SWIPE_DISTANCE_PX) return 1;
  if (deltaX >= SWIPE_DISTANCE_PX) return -1;
  return null;
}

/**
 * The images a click on one of the images of a Markdown text opens, in reading order: those of
 * the same text, which is what "next" goes through. A linked image (inside an <a>) keeps its link.
 */
export function imagesOfText(container: HTMLElement, clicked: HTMLImageElement): { images: LightboxImage[]; index: number } | null {
  if (clicked.closest("a")) return null;
  const shown = Array.from(container.querySelectorAll("img")).filter((image) => !image.closest("a"));
  const index = shown.indexOf(clicked);
  if (index < 0) return null;
  return { images: shown.map((image) => ({ url: image.src, name: image.alt || "image" })), index };
}
