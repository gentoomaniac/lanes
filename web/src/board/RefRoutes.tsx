import { useEffect, useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import { api } from "../api";
import { isId } from "../ids";
import { useSession } from "../session";
import { BoardPage } from "./BoardPage";
import { CardModal } from "./card/CardModal";

// The routes /b/LT and /b/LT/42 (board slug and card number) and /b/<board>/c/42 are for members:
// they are looked up (GET /api/refs) and the address then switches to the id form, which is the
// one that is copied and shared (see "Card numbers and board slugs" in docs/design.md).

interface RefTarget {
  board_id: string;
  card: { id: string } | null;
}

/** Looks the reference up and replaces the address with `pathOf(target)`; true when that failed. */
function useRefRedirect(ref: string, boardId: string | null, pathOf: (target: RefTarget) => string) {
  const navigate = useNavigate();
  const { search } = useLocation();
  const [isMissing, setIsMissing] = useState(false);
  useEffect(() => {
    let isCurrent = true;
    api.get<RefTarget>(`/refs/${encodeURIComponent(ref)}${boardId ? `?board_id=${boardId}` : ""}`).then(
      (target) => isCurrent && navigate({ pathname: pathOf(target), search }, { replace: true }),
      () => isCurrent && setIsMissing(true),
    );
    return () => {
      isCurrent = false;
    };
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- pathOf only reads what the reference names
  }, [ref, boardId, search, navigate]);
  return isMissing;
}

function NotFound({ what }: { what: string }) {
  const { user } = useSession();
  return (
    <p className="page-message">
      {what} was not found{user ? "" : ", or you have to log in to open it"}. <Link to={user ? "/" : "/login"}>{user ? "Back to your boards" : "Log in"}</Link>
    </p>
  );
}

/** /b/<id> opens the board; /b/LT and /b/LT/42 look the slug (and the number) up first. */
export function BoardEntry() {
  const { boardId = "" } = useParams();
  return isId(boardId) ? <BoardPage /> : <BoardBySlug slug={boardId} />;
}

function BoardBySlug({ slug }: { slug: string }) {
  const { pathname } = useLocation();
  // What follows the slug: nothing, a card number, or a path of the board such as /settings.
  const rest = pathname.slice(pathname.indexOf(slug) + slug.length);
  const number = /^\/(\d+)\/?$/.exec(rest)?.[1];
  const isMissing = useRefRedirect(number ? `${slug}-${number}` : slug, null, (target) =>
    target.card ? `/b/${target.board_id}/c/${target.card.id}` : `/b/${target.board_id}${rest}`,
  );
  return isMissing ? <NotFound what={number ? `Card ${slug}-${number}` : `Board ${slug}`} /> : <p className="page-message">Loading…</p>;
}

/** /b/<board>/c/<id> opens the card; /b/<board>/c/42 looks the number up on the board first. */
export function CardEntry() {
  const { boardId = "", cardId = "" } = useParams();
  return isId(cardId) ? <CardModal /> : <CardByNumber boardId={boardId} number={cardId} />;
}

function CardByNumber({ boardId, number }: { boardId: string; number: string }) {
  const isMissing = useRefRedirect(number, boardId, (target) => `/b/${target.board_id}/c/${target.card?.id}`);
  return isMissing ? <NotFound what={`Card ${number}`} /> : null;
}

/** /b/<board>/42 opens the card of that number. */
export function CardNumberEntry() {
  const { boardId = "", number = "" } = useParams();
  return <CardByNumber boardId={boardId} number={number} />;
}
