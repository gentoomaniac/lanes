import { useEffect, useState, type ReactNode } from "react";
import { Link, Navigate, useLocation, useParams } from "react-router";
import { api } from "../api";
import { ApiError } from "../httpResult";
import { isId } from "../ids";
import { useSession } from "../session";
import { BoardPage } from "./BoardPage";
import { useBoard } from "./BoardContext";
import { CardModal } from "./card/CardModal";
import { useAnnounceOpenBoard } from "./openBoard";
import { boardSegmentOf, cardAddressOf, cardIdPath, cardLookupPath, movedCardPath, type CardLookupAnswer } from "./cardRef";
import { isBoardResolved, knownBoardId, toKnownBoard, type KnownBoard } from "./knownBoard";
import { SHORT_REF } from "./paths";
import { rememberedBoardId } from "./rememberedSlugs";

// Members see boards as /b/LT and cards as /b/LT/42; the routes with ids stay for everybody else
// and for old links (see "Card numbers and board slugs" in docs/design.md). Slugs and numbers
// are looked up with GET /api/refs, which answers members only.

/** What GET /api/refs answers: the board a reference names or, for a card, the board it is on now. */
interface RefTarget {
  slug: string;
  board_id: string;
  card: { id: string; number: number; ref: string } | null;
}

type Lookup<T> = T | "missing" | "unreachable";

/**
 * What the GET of the path found; null while it runs (or when there is nothing to look up),
 * "missing" when the viewer has no access to what it names, "unreachable" when the server did not say.
 */
function useLookup<T>(path: string | null): Lookup<T> | null {
  const [found, setFound] = useState<{ path: string; target: Lookup<T> } | null>(null);
  useEffect(() => {
    if (path === null) return;
    let isCurrent = true;
    api.get<T>(path).then(
      (target) => isCurrent && setFound({ path, target }),
      (error) => isCurrent && setFound({ path, target: error instanceof ApiError && [401, 403, 404].includes(error.status) ? "missing" : "unreachable" }),
    );
    return () => {
      isCurrent = false;
    };
  }, [path]);
  return found?.path === path ? found.target : null;
}

/** What a lookup found, null while it runs, or when it found nothing. */
const foundBy = <T,>(lookup: Lookup<T> | null): T | null => (typeof lookup === "object" ? lookup : null);

type RefLookup = Lookup<RefTarget>;

function useRefTarget(ref: string | null, boardId?: string): RefLookup | null {
  return useLookup<RefTarget>(ref === null ? null : `/refs/${encodeURIComponent(ref)}${boardId ? `?board_id=${boardId}` : ""}`);
}

/**
 * Wraps the board routes: an address with a card (/b/LT/149, /b/<id>/149, a permalink
 * /b/<id>/c/<id>) is looked up before its board is opened, because the card may have moved to
 * another board and the old address still works for whoever may read the card where it is. An
 * address that names the wrong board is replaced with the id form of the right one, which
 * BoardPage turns into the slug form for members. Nothing is looked up for an address without a
 * card, for another card of a board that was looked up already, and for an address the app made
 * itself. A lookup that finds nothing or cannot be made (offline) leaves the existing flow to say
 * so or to open the saved board.
 */
export function CardRefEntry({ children }: { children: ReactNode }) {
  const { pathname, search, state } = useLocation();
  const address = cardAddressOf(pathname);
  const segment = boardSegmentOf(pathname);
  // The board segment that is on show, whether its address carries a card or not: a card of the
  // board that is open is opened from inside, and must not take the board down for a lookup.
  const [settledSegment, setSettledSegment] = useState<string | null>(null);
  const needsLookup = address !== null && segment !== settledSegment && !isBoardResolved(segment ?? "", state);
  const looked = useLookup<CardLookupAnswer>(needsLookup && address ? cardLookupPath(address) : null);
  const answer = foundBy(looked);
  const target = needsLookup && address && answer ? movedCardPath(address, answer) : null;
  const isSettled = !needsLookup || (looked !== null && !target);
  useEffect(() => {
    if (segment && isSettled) setSettledSegment(segment);
  }, [segment, isSettled]);
  if (needsLookup && looked === null) return <p className="page-message">Loading…</p>;
  if (target && answer) return <Navigate to={{ pathname: target, search }} replace state={{ boardId: answer.board_id }} />;
  return children;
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
  const target = foundBy(looked);
  // The number was the card's on this board before it moved: the card is on another board now.
  if (target?.card && target.board_id !== view.board.id) return <Navigate to={cardIdPath(target.board_id, target.card.id)} replace state={{ boardId: target.board_id }} />;
  const cardId = inView?.id ?? target?.card?.id;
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
