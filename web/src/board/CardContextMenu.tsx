import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { api } from "../api";
import { Icon, type IconName } from "../components/Icon";
import { MemberIdentity } from "../components/MemberIdentity";
import type { CardSummary } from "../types";
import { useAttempt, useBoard } from "./BoardContext";
import { AddLink } from "./card/CardLinks";
import { moveCardToListEnd, setCardLabel, setCardMember } from "./card/cardRequests";
import { colorValue } from "./colors";
import { placeBeside, VIEWPORT_MARGIN_PX, type Anchor } from "./menuPosition";
import { sortedLists } from "./model";

type SubmenuId = "members" | "labels" | "link" | "move";

/** The submenu that is open and the menu item that opened it (focus goes back to that item). */
interface OpenSubmenu {
  id: SubmenuId;
  trigger: HTMLElement;
}

interface CardContextMenuProps {
  card: CardSummary;
  /** Where the menu opens, in viewport coordinates. */
  point: { x: number; y: number };
  onClose: () => void;
}

/**
 * The menu of a card on the board (right click, the menu key or Shift+F10): the quick actions of
 * the card dialog that are worth a shortcut. It does the same requests as the dialog and keeps
 * the board view in step; our own changes cause no live event for this tab.
 */
export function CardContextMenu({ card, point, onClose }: CardContextMenuProps) {
  const { view, setView, reload, archiveChanged } = useBoard();
  const attempt = useAttempt();
  const [submenu, setSubmenu] = useState<OpenSubmenu | null>(null);
  const layerRef = useRef<HTMLDivElement>(null);

  const closeSubmenu = () => {
    submenu?.trigger.focus();
    setSubmenu(null);
  };

  useEffect(() => {
    const closeOnOutsideMouseDown = (event: MouseEvent) => {
      if (!layerRef.current?.contains(event.target as Node)) onClose();
    };
    // The board scrolls under the menu, a long label list inside it must stay scrollable.
    const closeOnScroll = (event: Event) => {
      if (!layerRef.current?.contains(event.target as Node)) onClose();
    };
    // Capture phase and stopped, so that nothing below reacts to the Escape that only closes the menu.
    const goBackOnEscape = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      if (submenu) closeSubmenu();
      else onClose();
    };
    document.addEventListener("mousedown", closeOnOutsideMouseDown);
    window.addEventListener("scroll", closeOnScroll, true);
    window.addEventListener("resize", onClose);
    window.addEventListener("keydown", goBackOnEscape, true);
    return () => {
      document.removeEventListener("mousedown", closeOnOutsideMouseDown);
      window.removeEventListener("scroll", closeOnScroll, true);
      window.removeEventListener("resize", onClose);
      window.removeEventListener("keydown", goBackOnEscape, true);
    };
  });

  const updateCard = (update: (current: CardSummary) => CardSummary) =>
    setView((current) => ({ ...current, cards: current.cards.map((existing) => (existing.id === card.id ? update(existing) : existing)) }));

  const toggleMember = (userId: string, shouldSelect: boolean) =>
    attempt(async () => {
      await setCardMember(card.id, userId, shouldSelect);
      updateCard((current) => ({ ...current, member_ids: shouldSelect ? [...current.member_ids, userId] : current.member_ids.filter((id) => id !== userId) }));
    });

  const toggleLabel = (labelId: string, shouldSelect: boolean) =>
    attempt(async () => {
      await setCardLabel(card.id, labelId, shouldSelect);
      updateCard((current) => ({ ...current, label_ids: shouldSelect ? [...current.label_ids, labelId] : current.label_ids.filter((id) => id !== labelId) }));
    });

  const moveToList = (listId: string) => {
    onClose();
    return attempt(async () => {
      const moved = await moveCardToListEnd(card, view, listId);
      updateCard((current) => ({ ...current, list_id: moved.listId, position: moved.position }));
      if (moved.shouldReloadBoard) await reload();
    });
  };

  const archive = () => {
    onClose();
    return attempt(async () => {
      await api.patch(`/cards/${card.id}`, { archived: true });
      archiveChanged();
      setView((current) => ({ ...current, cards: current.cards.filter((existing) => existing.id !== card.id) }));
      if (card.link_count > 0) await reload();
    });
  };

  const toggleSubmenu = (id: SubmenuId, trigger: HTMLElement) =>
    setSubmenu((current) => (current?.id === id ? null : { id, trigger }));

  const handleKeyDown = (event: KeyboardEvent) => {
    const item = event.target as HTMLElement;
    const panel = item.closest<HTMLElement>("[data-menu-panel]");
    // Inside the fields of the link panel the keys belong to the field.
    if (!panel || !item.matches('[role^="menuitem"]')) return;
    const items = Array.from(panel.querySelectorAll<HTMLElement>('[role^="menuitem"]'));
    const position = items.indexOf(item);
    const focusItem = (index: number) => items[(index + items.length) % items.length].focus();
    switch (event.key) {
      case "ArrowDown":
        focusItem(position + 1);
        break;
      case "ArrowUp":
        focusItem(position - 1);
        break;
      case "Home":
        focusItem(0);
        break;
      case "End":
        focusItem(-1);
        break;
      case "ArrowRight":
        if (item.dataset.submenu && submenu?.id !== item.dataset.submenu) item.click();
        break;
      case "ArrowLeft":
        if (submenu) closeSubmenu();
        break;
      case "Tab":
        onClose();
        return;
      default:
        return;
    }
    event.preventDefault();
  };

  const submenuItem = (id: SubmenuId, icon: IconName, label: string) => (
    <button
      role="menuitem"
      className="menu-item"
      tabIndex={-1}
      data-submenu={id}
      aria-haspopup="true"
      aria-expanded={submenu?.id === id}
      onClick={(event) => toggleSubmenu(id, event.currentTarget)}
    >
      <Icon name={icon} size={16} /> {label}
      <span className="menu-submenu-mark">
        <Icon name="move" size={12} />
      </span>
    </button>
  );

  const otherLists = sortedLists(view.lists).filter((list) => list.id !== card.list_id);

  return createPortal(
    // Not a child of the card: its clicks and keys must not open the card.
    <div ref={layerRef} className="context-menu-layer" onKeyDown={handleKeyDown} onContextMenu={(event) => event.preventDefault()}>
      <MenuPanel label="Card actions" role="menu" anchor={{ left: point.x, right: point.x, top: point.y }}>
        {submenuItem("members", "user", "Assign members")}
        {submenuItem("labels", "tag", "Add labels")}
        {submenuItem("link", "link", "Link to card")}
        <div className="menu-separator" role="separator" />
        {submenuItem("move", "move", "Move to list")}
        <button role="menuitem" className="menu-item" tabIndex={-1} onClick={() => void archive()}>
          <Icon name="archive" size={16} /> Archive
        </button>
      </MenuPanel>
      {submenu && (
        <MenuPanel key={submenu.id} label={SUBMENU_LABELS[submenu.id]} role={submenu.id === "link" ? "group" : "menu"} anchor={submenu.trigger.getBoundingClientRect()}>
          {submenu.id === "members" &&
            (view.members.length === 0 ? (
              <EmptyNote>No members on this board.</EmptyNote>
            ) : (
              view.members.map((member) => {
                const isAssigned = card.member_ids.includes(member.user_id);
                return (
                  <CheckItem key={member.user_id} isChecked={isAssigned} onToggle={() => void toggleMember(member.user_id, !isAssigned)}>
                    <MemberIdentity person={member} avatarSize="sm" />
                  </CheckItem>
                );
              })
            ))}
          {submenu.id === "labels" &&
            (view.labels.length === 0 ? (
              <EmptyNote>No labels on this board.</EmptyNote>
            ) : (
              view.labels.map((label) => {
                const isSet = card.label_ids.includes(label.id);
                return (
                  <CheckItem key={label.id} isChecked={isSet} onToggle={() => void toggleLabel(label.id, !isSet)}>
                    <span className="label-swatch" style={{ background: colorValue(label.color) }}>
                      {label.name}
                    </span>
                  </CheckItem>
                );
              })
            ))}
          {submenu.id === "link" && (
            <AddLink
              cardId={card.id}
              boardId={view.board.id}
              onAdded={() => {
                onClose();
                void reload();
              }}
            />
          )}
          {submenu.id === "move" &&
            (otherLists.length === 0 ? (
              <EmptyNote>No other list on this board.</EmptyNote>
            ) : (
              otherLists.map((list) => (
                <button key={list.id} role="menuitem" className="menu-item" tabIndex={-1} onClick={() => void moveToList(list.id)}>
                  {list.title}
                </button>
              ))
            ))}
        </MenuPanel>
      )}
    </div>,
    document.body,
  );
}

const SUBMENU_LABELS: Record<SubmenuId, string> = {
  members: "Assign members",
  labels: "Add labels",
  link: "Link to card",
  move: "Move to list",
};

/** A floating list of menu items beside its anchor; takes focus once it is placed. */
function MenuPanel({ label, role, anchor, children }: { label: string; role: "menu" | "group"; anchor: Anchor; children: ReactNode }) {
  const panelRef = useRef<HTMLDivElement>(null);
  // Hidden until placed: its size is only known after it rendered, and hidden elements cannot take focus.
  const [style, setStyle] = useState<CSSProperties>({ visibility: "hidden" });

  useLayoutEffect(() => {
    const size = panelRef.current!.getBoundingClientRect();
    const place = placeBeside(anchor, size, { width: window.innerWidth, height: window.innerHeight });
    setStyle({ ...place, maxHeight: window.innerHeight - 2 * VIEWPORT_MARGIN_PX });
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- placed once, where the menu opened; a moving anchor would make it jump
  }, []);

  const isPlaced = style.visibility !== "hidden";
  useEffect(() => {
    if (isPlaced) panelRef.current?.querySelector<HTMLElement>('input, [role^="menuitem"]')?.focus();
  }, [isPlaced]);

  return (
    <div ref={panelRef} className="popover context-menu" role={role} aria-label={label} data-menu-panel style={style}>
      {children}
    </div>
  );
}

function CheckItem({ isChecked, onToggle, children }: { isChecked: boolean; onToggle: () => void; children: ReactNode }) {
  return (
    <button role="menuitemcheckbox" aria-checked={isChecked} className="menu-item" tabIndex={-1} onClick={onToggle}>
      <span className="menu-check">{isChecked && <Icon name="check" size={14} />}</span>
      {children}
    </button>
  );
}

function EmptyNote({ children }: { children: ReactNode }) {
  return <div className="menu-note">{children}</div>;
}
