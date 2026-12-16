import { useEffect, useState, type KeyboardEvent } from "react";

/** Where an arrow key moves the highlight in a list of `count` items, wrapping around; null for other keys. */
export function movedSelection(key: string, activeIndex: number, count: number): number | null {
  if (key === "ArrowDown") return (activeIndex + 1) % count;
  if (key === "ArrowUp") return (activeIndex + count - 1) % count;
  return null;
}

/**
 * Keyboard selection for a list that belongs to a text field (autocomplete): arrows move the
 * highlight, Enter picks. Feed it the field's key presses through handleKeyDown, which returns
 * true when it used the key. `items` must keep its identity between renders unless it changed:
 * the highlight goes back to the first item whenever it changes.
 */
export function useListSelection<T>(items: T[] | null, onPick: (item: T) => void) {
  const [activeIndex, setActiveIndex] = useState(0);
  useEffect(() => setActiveIndex(0), [items]);

  const handleKeyDown = (event: KeyboardEvent): boolean => {
    if (!items?.length) return false;
    const movedIndex = movedSelection(event.key, activeIndex, items.length);
    if (movedIndex !== null) {
      setActiveIndex(movedIndex);
    } else if (event.key === "Enter") {
      onPick(items[activeIndex]);
    } else {
      return false;
    }
    return true;
  };
  return { activeIndex, handleKeyDown };
}
