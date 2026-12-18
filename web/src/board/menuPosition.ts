export interface Size {
  width: number;
  height: number;
}

/** The place a menu opens beside; a click is a rectangle without size (left equals right). */
export interface Anchor {
  left: number;
  right: number;
  top: number;
}

export const VIEWPORT_MARGIN_PX = 8;

/**
 * Where a menu of this size goes: to the right of the anchor, on its left when that does not
 * fit, and always inside the viewport (shifted up when it would run out at the bottom).
 */
export function placeBeside(anchor: Anchor, size: Size, viewport: Size): { left: number; top: number } {
  const fitsRight = anchor.right + size.width <= viewport.width - VIEWPORT_MARGIN_PX;
  const preferredLeft = fitsRight ? anchor.right : anchor.left - size.width;
  return {
    left: clamp(preferredLeft, viewport.width - size.width),
    top: clamp(anchor.top, viewport.height - size.height),
  };
}

function clamp(position: number, farthest: number): number {
  return Math.max(VIEWPORT_MARGIN_PX, Math.min(position, farthest - VIEWPORT_MARGIN_PX));
}
