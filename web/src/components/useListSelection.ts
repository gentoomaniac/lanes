import { useEffect, useState, type KeyboardEvent } from "react";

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
    if (event.key === "ArrowDown") {
      setActiveIndex((index) => (index + 1) % items.length);
    } else if (event.key === "ArrowUp") {
      setActiveIndex((index) => (index + items.length - 1) % items.length);
    } else if (event.key === "Enter") {
      onPick(items[activeIndex]);
    } else {
      return false;
    }
    return true;
  };
  return { activeIndex, handleKeyDown };
}
