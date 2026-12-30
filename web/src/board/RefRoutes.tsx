import { useEffect, useState } from "react";
import { Link, Navigate, useLocation, useParams } from "react-router";
import { api } from "../api";
import { ApiError } from "../httpResult";
import { isId } from "../ids";
import { useSession } from "../session";
import { BoardPage } from "./BoardPage";
import { useBoard } from "./BoardContext";
import { CardModal } from "./card/CardModal";
import { useAnnounceOpenBoard } from "./openBoard";
import { knownBoardId, toKnownBoard, type KnownBoard } from "./knownBoard";
import { SHORT_REF } from "./paths";
import { rememberedBoardId } from "./rememberedSlugs";

// Members see boards as /b/LT and cards as /b/LT/42; the routes with ids stay for everybody else
// and for old links (see "Card numbers and board slugs" in docs/design.md). Slugs and numbers
// are looked up with GET /api/refs, which answers members only.

interface RefTarget {
  board_id: string;
  card: { id: string } | null;
}

type RefLookup = RefTarget | "missing" | "unreachable";

/**
 * What the lookup found; null while it runs (or when there is nothing to look up), "missing" when
 * the reference names nothing the viewer has a role on, "unreachable" when the server did not say.
 */
function useRefTarget(ref: string | null, boardId?: string): RefLookup | null {
  const [found, setFound] = useState<{ key: string; target: RefLookup } | null>(null);
  const key = `${ref}@${boardId ?? ""}`;
  useEffect(() => {
    if (ref === null) return;
    let isCurrent = true;
    api.get<RefTarget>(`/refs/${encodeURIComponent(ref)}${boardId ? `?board_id=${boardId}` : ""}`).then(
      (target) => isCurrent && setFound({ key, target }),
      (error) => isCurrent && setFound({ key, target: error instanceof ApiError && [401, 403, 404].includes(error.status) ? "missing" : "unreachable" }),
    );
    return () => {
      isCurrent = false;
    };
  }, [ref, boardId, key]);
  return found?.key === key ? found.target : null;
}

function NotFound({ what }: { what: string }) {
  const { user } = useSession();
  return (
    <p className="page-message">
      {what} was not found{user ? "" : ", or you have to log in to open it"}. <Link to={user ? "/" : "/login"}>{user ? "Back to your boards" : "Log in"}</Link>
    </p>
  );
}

/**
 * /b/<id> opens the board as it is; /b/LT looks the slug up first. The page works on the id
 * either way, and the address changes only in BoardPage, which knows the viewer's role.
 */
export function BoardEntry() {
  const { boardId: segment = "" } = useParams();
  const { state } = useLocation();
  const { user } = useSession();
  // BoardPage leaves the id it resolved in the state of its own address changes (the slug was
  // renamed, an id became a slug); later addresses of the same board (a card, the settings) carry
  // none. Both spare a lookup and keep the page from reloading.
  const [known, setKnown] = useState<KnownBoard | null>(null);
  const knownId = knownBoardId(segment, state, known);
  const isSlug = !isId(segment);
  const looked = useRefTarget(isSlug && !knownId ? segment : null);
  // Offline, the slug cannot be looked up, but a board saved for reading can still be opened by its id.
  const remembered = looked === "unreachable" && user ? rememberedBoardId(user.id, segment) : undefined;
  const boardId = isSlug ? (knownId ?? remembered ?? (typeof looked === "object" ? looked?.board_id : undefined)) : segment;
  useEffect(() => {
    if (isSlug && boardId) setKnown(toKnownBoard(segment, boardId));
  }, [isSlug, segment, boardId]);
  useAnnounceOpenBoard(boardId);
  if (isSlug && !boardId && looked === "missing") return <NotFound what={`Board ${segment}`} />;
  if (isSlug && !boardId && looked === "unreachable") return <p className="page-message">The board could not be looked up. Reload when the connection is back.</p>;
  return boardId ? <BoardPage boardId={boardId} /> : <p className="page-message">Loading…</p>;
}

/** /b/<board>/c/<id> opens the card; /b/<board>/c/42 is the card of that number. */
export function CardEntry() {
  const { cardId = "" } = useParams();
  return isId(cardId) ? <CardModal cardId={cardId} /> : <CardByNumber number={cardId} />;
}

/** /b/<board>/42 opens the card of that number. */
export function CardNumberEntry() {
  const { number = "" } = useParams();
  return <CardByNumber number={number} />;
}

function CardByNumber({ number }: { number: string }) {
  const { view } = useBoard();
  const inView = view.cards.find((card) => card.number === Number(number));
  // An archived card is not in the view; the server finds it.
  const looked = useRefTarget(inView ? null : number, view.board.id);
  const cardId = inView?.id ?? (typeof looked === "object" ? looked?.card?.id : undefined);
  if (cardId) return <CardModal cardId={cardId} />;
  return looked === "missing" ? <NotFound what={`Card ${number}`} /> : null;
}

/** /LT-42 (any case) is the short form of /b/LT/42. */
export function ShortRefEntry() {
  const { shortRef = "" } = useParams();
  const { search } = useLocation();
  const match = SHORT_REF.exec(shortRef);
  if (!match) return <NotFound what="This page" />;
  return <Navigate to={{ pathname: `/b/${match[1].toUpperCase()}/${match[2]}`, search }} replace />;
}
