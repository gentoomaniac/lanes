import { useMemo, useState } from "react";
import { api } from "../api";
import { sortedLists } from "../board/model";
import { linkChangesOfMove, matchLabels } from "../board/card/labelMatching";
import { boardsOfGroups } from "../boardGroups";
import { Dialog, DialogHeader } from "../components/Dialog";
import { FormError } from "../components/FormError";
import { newestRequestGuard } from "../newestRequest";
import type { Board, BoardGroups, BoardView, CardDetail, CardLink, LinkType } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";

interface MoveToBoardDialogProps {
  /** The card to move: from the inbox (the card has none of the board's parts) or from the board it is on. */
  card: Pick<CardDetail, "id" | "title"> & Partial<Pick<CardDetail, "ref" | "labels" | "members">>;
  /** The board the card is on; null for a card of the inbox. */
  fromBoard: { id: string; title: string } | null;
  onClose: () => void;
  /** Called with the card as it is on the board, after it moved. */
  onMoved: (card: CardDetail) => void;
}

/**
 * Moves a card out of the inbox, or from its board to another: pick a board where you are an editor,
 * a list of it and the place in it. It says what changes, because the card becomes visible to other
 * people (from the inbox) or gets another reference and loses what the new board has no place for.
 */
export function MoveToBoardDialog({ card, fromBoard, onClose, onMoved }: MoveToBoardDialogProps) {
  const { data: groups, error: loadError } = useLoad<BoardGroups>("/boards");
  const { run, error: moveError, isBusy } = useAction();
  const [query, setQuery] = useState("");
  const [target, setTarget] = useState<BoardView | null>(null);
  const [listId, setListId] = useState("");
  const [placement, setPlacement] = useState<"top" | "bottom">("bottom");
  // What the move does to the links of a card of a board: those of a type local to the board.
  const { data: links } = useLoad<CardLink[]>(fromBoard ? `/cards/${card.id}/links` : null);
  const { data: linkTypes } = useLoad<LinkType[]>(fromBoard ? `/link-types?board_id=${fromBoard.id}` : null);

  const beginPick = useMemo(newestRequestGuard, []);
  const boards = useMemo(
    () => (groups ? boardsOfGroups(groups).filter((board) => !board.archived && !board.is_template && board.id !== fromBoard?.id) : []),
    [groups, fromBoard],
  );
  const shown = boards.filter((board) => board.title.toLowerCase().includes(query.trim().toLowerCase()));
  const openLists = target ? sortedLists(target.lists).filter((list) => !list.archived) : [];
  const canMoveThere = target !== null && (target.my_role === "editor" || target.my_role === "owner");

  // The role of the user is only known from the board itself: the listing has none.
  const pickBoard = async (board: Board) => {
    setTarget(null);
    // Only the board picked last counts: an answer for an earlier pick arrives late and is dropped.
    const isNewest = beginPick();
    await run(async () => {
      const view = await api.get<BoardView>(`/boards/${board.id}`);
      if (!isNewest()) return;
      setTarget(view);
      setListId(sortedLists(view.lists).find((list) => !list.archived)?.id ?? "");
    });
  };

  const move = () =>
    run(async () => {
      const route = fromBoard ? `/cards/${card.id}/move-board` : `/inbox/cards/${card.id}/move`;
      onMoved(await api.post<CardDetail>(route, { list_id: listId, placement }));
    });

  return (
    <Dialog title="Move to board" onClose={onClose}>
      <DialogHeader title="Move to board" onClose={onClose} />
      <div className="dialog-body stack">
        <p>
          {fromBoard
            ? `Move “${card.title}” to another board where you are an editor. It keeps its description, checklists, files, comments and history, and gets the next number of that board.`
            : `Move “${card.title}” to a board where you are an editor. It keeps its description, checklists, files and comments, gets the next number of that board, and leaves your inbox.`}
        </p>
        <label>
          Find a board
          <input type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Board title" autoFocus />
        </label>
        <ul className="picker-list move-board-list">
          {shown.map((board) => (
            <li key={board.id}>
              <button className={`menu-item ${target?.board.id === board.id ? "selected" : ""}`} aria-pressed={target?.board.id === board.id} onClick={() => void pickBoard(board)}>
                {board.title}
              </button>
            </li>
          ))}
          {groups && shown.length === 0 && <li className="hint">No board of that name.</li>}
        </ul>
        {target && !canMoveThere && <p className="form-error">You can only read “{target.board.title}”. Ask an editor of it, or pick another board.</p>}
        {target && canMoveThere && (
          <>
            <div className="row">
              <label>
                List
                <select value={listId} onChange={(e) => setListId(e.target.value)}>
                  {openLists.map((list) => (
                    <option key={list.id} value={list.id}>
                      {list.title}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                Place
                <select value={placement} onChange={(e) => setPlacement(e.target.value as "top" | "bottom")}>
                  <option value="bottom">At the bottom</option>
                  <option value="top">At the top</option>
                </select>
              </label>
            </div>
            {openLists.length === 0 && <p className="form-error">This board has no open list. Add one first.</p>}
            {fromBoard ? (
              <WhatChangesBetweenBoards card={card} fromBoard={fromBoard} target={target} links={links} linkTypes={linkTypes} />
            ) : (
              <p className="hint">
                Labels and members do not carry over: the card has none. The card, <strong>its whole history, its comments</strong> (with their @-mentions, whose people were never notified while the
                card was private) <strong>and its files</strong> become visible to everyone who can read “{target.board.title}”
                {target.board.visibility === "world" && <strong>, which is public: anyone with its link</strong>}.
              </p>
            )}
          </>
        )}
        <FormError message={moveError || loadError} role="alert" />
        <div className="dialog-footer">
          <button className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button danger" disabled={!canMoveThere || !listId || isBusy} onClick={() => void move()}>
            {target ? `Move to ${target.board.title}` : "Move"}
          </button>
        </div>
      </div>
    </Dialog>
  );
}

interface WhatChangesProps {
  card: MoveToBoardDialogProps["card"];
  fromBoard: { id: string; title: string };
  target: BoardView;
  links: CardLink[] | null;
  linkTypes: LinkType[] | null;
}

/** What the move does to the card's reference, labels, members and links, as the server will do it. */
function WhatChangesBetweenBoards({ card, fromBoard, target, links, linkTypes }: WhatChangesProps) {
  // The preview has no label limit to count against: the server drops what the board's limit does not allow.
  const labels = matchLabels(card.labels ?? [], target.labels, Number.POSITIVE_INFINITY);
  // The board view lists every member with their effective role (owner, explicit and through a
  // team, viewers included), which is the server's rule: whoever has a role of at least viewer stays.
  const leaving = (card.members ?? []).filter((member) => !target.members.some((candidate) => candidate.user_id === member.user_id));
  const linkChanges = links && linkTypes ? linkChangesOfMove(links, linkTypes) : null;
  return (
    <ul className="hint">
      <li>
        {card.ref ? <strong>{card.ref}</strong> : "Its reference"} becomes a reference of “{target.board.title}”. {card.ref ?? "The old one"} keeps opening the card for everybody who can read it there.
      </li>
      <li>
        Everyone who can read “{fromBoard.title}” but not “{target.board.title}” sees only that the card left. People who read “{target.board.title}” see its history.
      </li>
      {labels.dropped.length > 0 && <li>Labels without a label of that name there are dropped: {labels.dropped.map((label) => label.name || label.color).join(", ")}.</li>}
      {leaving.length > 0 && <li>Members who are no members of “{target.board.title}” leave the card: {leaving.map((member) => member.name).join(", ")}. So do watchers who are not.</li>}
      {linkChanges && linkChanges.converted.length > 0 && <li>{linkChanges.converted.length} link(s) of a type of “{fromBoard.title}” become the same type everywhere.</li>}
      {linkChanges && linkChanges.dropped.length > 0 && <li>Links of a type that only exists on “{fromBoard.title}” are removed: {linkChanges.dropped.map((link) => link.name).join(", ")}.</li>}
    </ul>
  );
}
