import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";
import { useLocation, useNavigate, useParams } from "react-router";
import { api, errorMessage } from "../../api";
import { ApiError } from "../../httpResult";
import { newestRequestGuard } from "../../newestRequest";
import { CopyButton } from "../../components/CopyField";
import { Dialog } from "../../components/Dialog";
import { Icon, type IconName } from "../../components/Icon";
import { InlineEdit } from "../../components/InlineEdit";
import { MoveToBoardDialog } from "../../pages/MoveToBoardDialog";
import { Popover } from "../../components/Popover";
import { BoardContext, useAttempt, useBoard } from "../BoardContext";
import { colorValue } from "../colors";
import { sortedLists, toSummary, upsertCard } from "../model";
import { cardIdPath } from "../cardRef";
import { cardPath } from "../paths";
import type { CardDetail } from "../../types";
import { CardAttachments, useAttachmentUploads } from "./CardAttachments";
import { CardChecklists } from "./CardChecklists";
import { CardActivity } from "./CardActivity";
import { CardDescription } from "./CardDescription";
import { CardLinks } from "./CardLinks";
import { CardMeta } from "./CardMeta";
import "./card.css";
import { useConfirm } from "../../components/Confirm";
import { LinkPreview, LinkPreviewPlaceholder, useShowsLinkPreviews } from "../LinkPreview";
import { ReactionBar } from "../../reactions/ReactionBar";
import { moveCardToListEnd } from "./cardRequests";
import { CardQuickActions } from "./CardQuickActions";

function Section({ icon, title, children }: { icon: IconName; title: string; children: ReactNode }) {
  return (
    <section className="card-section">
      <h3>
        <Icon name={icon} size={16} /> {title}
      </h3>
      {children}
    </section>
  );
}

export function CardModal({ cardId }: { cardId: string }) {
  // The address's own form of the board (slug or id), so that closing the dialog keeps it.
  const { boardId: boardSegment } = useParams();
  const navigate = useNavigate();
  const board = useBoard();
  const { kind, view, canEdit: canEditBoard, setView, reload, showError, subscribe, archiveChanged, moveToBoard } = board;
  const isInbox = kind === "inbox";
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [card, setCard] = useState<CardDetail | null>(null);
  const [loadError, setLoadError] = useState("");
  // The first load and every event refetch share one guard, like the board's in BoardPage.
  const beginCardRequest = useMemo(newestRequestGuard, []);
  const [isDraggingFiles, setIsDraggingFiles] = useState(false);
  const [isMovingToBoard, setIsMovingToBoard] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const showsLinkPreviews = useShowsLinkPreviews();
  const { uploads, uploadFiles, uploadFile } = useAttachmentUploads(card, (update) => setCard((current) => current && update(current)));

  const { search } = useLocation();
  // Keeps the filter in the URL query when the dialog closes; a card of the inbox goes back to the inbox page.
  const close = useCallback(() => navigate({ pathname: isInbox ? "/inbox" : `/b/${boardSegment}`, search }), [navigate, isInbox, boardSegment, search]);

  useEffect(() => {
    setCard(null);
    setLoadError("");
    const isNewest = beginCardRequest();
    api.get<CardDetail>(`/cards/${cardId}`).then(
      (loaded) => isNewest() && setCard(loaded),
      (e) => isNewest() && setLoadError(errorMessage(e)),
    );
  }, [cardId, beginCardRequest]);

  // Live updates: refetch when another tab changed this card (or something whose card is
  // unknown), and close the dialog when the card is gone or was archived meanwhile.
  const isArchived = useRef(false);
  isArchived.current = card?.archived ?? false;
  const isLoaded = useRef(false);
  isLoaded.current = card !== null;
  useEffect(
    () =>
      subscribe((event) => {
        if (event.card_id && event.card_id !== cardId) return;
        const closeWithNotice = (notice: string) => {
          showError(notice);
          close();
        };
        // A card that was deleted and one that moved to a board of its own are told apart by the
        // refetch: the card is still there (on another board) for those who may read it, and
        // gone for everybody else. The words for the second case say nothing of where it went.
        const isDeleted = event.type === "card.deleted";
        const isNewest = beginCardRequest();
        api.get<CardDetail>(`/cards/${cardId}`).then(
          (fresh) => {
            if (!isNewest()) return;
            if (fresh.archived && !isArchived.current) closeWithNotice("This card was archived.");
            else {
              setCard(fresh);
              setLoadError("");
            }
          },
          (e) => {
            if (!isNewest()) return;
            if (e instanceof ApiError && e.status === 404) closeWithNotice(isDeleted ? "This card is no longer on this board." : "This card is no longer available.");
            // The refetch outdated the first load, so nothing else would show this.
            else if (!isLoaded.current) setLoadError(errorMessage(e));
          },
        );
      }),
    [subscribe, cardId, close, showError, beginCardRequest],
  );

  // A card that is on another board than the dialog's (it moved, or the address named the old board)
  // opens on its own board, by the address every reader of it may open.
  const cardBoardId = card?.board_id;
  useEffect(() => {
    if (cardBoardId && !isInbox && cardBoardId !== view.board.id) navigate({ pathname: cardIdPath(cardBoardId, cardId), search }, { replace: true, state: { boardId: cardBoardId } });
  }, [cardBoardId, isInbox, view.board.id, cardId, search, navigate]);

  // Keeps the card front on the board in step with every change made in the dialog.
  useEffect(() => {
    if (!card || card.board_id !== view.board.id) return;
    setView((current) => ({ ...current, cards: card.archived ? current.cards.filter((existing) => existing.id !== card.id) : upsertCard(current.cards, toSummary(card)) }));
  }, [card, setView, view.board.id]);

  if (loadError) {
    return (
      <Dialog title="Card" onClose={close}>
        <p className="dialog-body form-error">{loadError}</p>
      </Dialog>
    );
  }
  if (!card) return null;
  // An archived card is read-only until it is restored.
  const canEdit = canEditBoard && !card.archived;

  // The sections below only render once the card is loaded. An answer that comes in after another
  // card was opened must not change that one.
  const setLoadedCard: Dispatch<SetStateAction<CardDetail>> = (update) =>
    setCard((current) => (current?.id === card.id ? (typeof update === "function" ? update(current) : update) : current));
  const list = view.lists.find((candidate) => candidate.id === card.list_id);

  // Done, archived and the list decide what a linked card blocks, so the board is refetched for those.
  const patchCard = (patch: Record<string, unknown>) =>
    attempt(async () => {
      const isNewest = beginCardRequest();
      const saved = await api.patch<CardDetail>(`/cards/${card.id}`, patch);
      // The answer of a card we left is not shown, and a newer load (an event refetch that the
      // change itself caused, say) wins over it: that one is read after the change.
      if (isNewest()) setCard(saved);
      if ("archived" in patch) archiveChanged();
      if (card.link_count > 0) await reload();
    });

  const dismissLinkPreview = (url: string) =>
    attempt(async () => {
      const isNewest = beginCardRequest();
      const saved = await api.post<CardDetail>(`/cards/${card.id}/dismissed-link-previews`, { url });
      if (isNewest()) setCard(saved);
    });

  const moveToList = (listId: string) =>
    attempt(async () => {
      const moved = await moveCardToListEnd(card, view, listId);
      setLoadedCard((current) => ({ ...current, list_id: moved.listId, position: moved.position }));
      if (moved.shouldReloadBoard) await reload();
    });

  const deleteCard = () =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete card?",
        message: "This deletes the card for good. This cannot be undone. The board log keeps its title and number.",
        confirmLabel: "Delete card",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/cards/${card.id}`);
      archiveChanged();
      close();
    });

  return (
    // An archived card is read-only for everything below, which asks the board context.
    <BoardContext.Provider value={{ ...board, canEdit }}>
      <Dialog title={card.title} onClose={close} className="card-dialog">
        {view.board.show_covers &&
          (card.cover_attachment_id ? (
            <img className="card-dialog-cover-image" src={`/api/attachments/${card.cover_attachment_id}`} alt="" />
          ) : (
            card.cover_color && <div className="card-dialog-cover" style={{ background: colorValue(card.cover_color) }} />
          ))}
        <button className="icon-button card-dialog-close" onClick={close} aria-label="Close">
          ✕
        </button>
        <div
          className={`card-dialog-body ${isDraggingFiles ? "dragging-files" : ""}`}
          onDragOver={(event) => {
            if (!canEdit || !event.dataTransfer.types.includes("Files")) return;
            // A text field that takes files itself (useFileUploads) has prevented the default already.
            const isForField = event.defaultPrevented;
            event.preventDefault();
            setIsDraggingFiles(!isForField);
          }}
          onDragLeave={(event) => event.currentTarget.contains(event.relatedTarget as Node | null) || setIsDraggingFiles(false)}
          onDrop={(event) => {
            if (!canEdit) return;
            setIsDraggingFiles(false);
            if (event.defaultPrevented) return;
            event.preventDefault();
            uploadFiles(Array.from(event.dataTransfer.files));
          }}
        >
          <div className="card-dialog-title">
            <h2>
              {card.marker && <span className="card-marker">{card.marker}</span>}
              <InlineEdit label="card title" isMultiline value={card.title} isReadOnly={!canEdit} onSave={(title) => void patchCard({ title })} />
            </h2>
            <div className="card-location">
              <span className="hint">
                {isInbox ? (
                  <strong>Inbox</strong>
                ) : (
                  <>
                    {view.board.title} · <strong>{list?.title}</strong>
                  </>
                )}
              </span>
              {/* An inbox card has no number: it gets one on the board it moves to. */}
              {!isInbox && (
                <>
                  <span className="card-ref" title="The card's number on this board">
                    {card.ref}
                  </span>
                  <CopyButton text={card.ref} label={`Copy ${card.ref}`} />
                </>
              )}
              {/* The link keeps the id route, which also opens for readers who are no members. */}
              <CopyButton text={`${window.location.origin}${isInbox ? `/inbox/c/${card.id}` : cardPath(view.board, card, view.my_role)}`} label="Copy link" />
              {isInbox && canEdit && moveToBoard && (
                <button className="button" onClick={() => moveToBoard(card)}>
                  <Icon name="move" size={14} /> Move to board…
                </button>
              )}
              {!isInbox && canEdit && !card.is_template && (
                <button className="button" onClick={() => setIsMovingToBoard(true)}>
                  <Icon name="move" size={14} /> Move to board…
                </button>
              )}
              {!isInbox && canEdit && (
                <Popover button={<><Icon name="move" size={14} /> Move</>} buttonClassName="button" title="Move to list">
                  {(closePopover) => (
                    <div className="menu">
                      {sortedLists(view.lists).map((candidate) => (
                        <button
                          key={candidate.id}
                          className="menu-item"
                          disabled={candidate.id === card.list_id}
                          onClick={() => {
                            closePopover();
                            void moveToList(candidate.id);
                          }}
                        >
                          {candidate.title}
                          {candidate.id === card.list_id && " (current)"}
                        </button>
                      ))}
                    </div>
                  )}
                </Popover>
              )}
            </div>
            {card.archived && <p className="archived-banner">This card is archived.</p>}
          </div>

          <CardQuickActions card={card} canEditBoard={canEditBoard} setCard={setLoadedCard} patchCard={patchCard} onChooseFiles={() => fileInput.current?.click()} onDelete={() => void deleteCard()} />
          {canEdit && (
            <input
              ref={fileInput}
              type="file"
              multiple
              hidden
              aria-label="Upload attachments"
              onChange={(event) => {
                uploadFiles(Array.from(event.target.files ?? []));
                event.target.value = "";
              }}
            />
          )}

          <div className="card-main">
            <CardMeta card={card} patchCard={patchCard} />

            {!isInbox && (
              <ReactionBar
                path={`/cards/${card.id}`}
                reactions={card.reactions}
                canReact={canEdit}
                onChange={(reactions) => setLoadedCard((current) => ({ ...current, reactions }))}
                markRequest={beginCardRequest.mark}
              />
            )}

            <Section icon="description" title="Description">
              <CardDescription
                card={card}
                canEdit={canEdit}
                uploadFile={uploadFile}
                onSave={(description, dismissLinkPreviews) => patchCard({ description, ...(dismissLinkPreviews.length > 0 && { dismiss_link_previews: dismissLinkPreviews }) })}
              />
            </Section>

            {showsLinkPreviews && card.link_previews.length + card.pending_link_previews.length > 0 && (
              <Section icon="link" title="Links">
                <div className="link-previews">
                  {card.link_previews.map((preview) => (
                    <LinkPreview key={preview.url} cardId={card.id} preview={preview} variant="large" onRemove={canEdit ? () => void dismissLinkPreview(preview.url) : undefined} />
                  ))}
                  {card.pending_link_previews.map((url) => (
                    <LinkPreviewPlaceholder key={url} url={url} status="Loading preview…" onRemove={canEdit ? () => void dismissLinkPreview(url) : undefined} />
                  ))}
                </div>
              </Section>
            )}

            {(canEdit || card.attachments.length > 0) && (
              <Section icon="attachment" title="Attachments">
                <CardAttachments
                  card={card}
                  setCard={setLoadedCard}
                  uploads={uploads}
                  onChooseFiles={() => fileInput.current?.click()}
                  onSetCover={(attachmentId) => void patchCard({ cover_attachment_id: attachmentId })}
                />
              </Section>
            )}

            <CardChecklists card={card} setCard={setLoadedCard} />

            {!isInbox && <CardLinks card={card} />}

            <Section icon="comment" title="Activity">
              <CardActivity card={card} setCard={setLoadedCard} />
            </Section>
          </div>
        </div>
      </Dialog>
      {isMovingToBoard && (
        <MoveToBoardDialog
          card={card}
          fromBoard={view.board}
          onClose={() => setIsMovingToBoard(false)}
          onMoved={(moved) => {
            // This tab gets no event of its own move: the card is gone from this board's view now,
            // and the page opens the card on its new board, by the address every reader of it may open.
            setView((current) => ({ ...current, cards: current.cards.filter((existing) => existing.id !== moved.id) }));
            navigate({ pathname: cardIdPath(moved.board_id, moved.id) }, { state: { boardId: moved.board_id } });
          }}
        />
      )}
    </BoardContext.Provider>
  );
}

/** The inbox route's card dialog: the card is named by the address. */
export function InboxCardModal() {
  const { cardId = "" } = useParams();
  return <CardModal cardId={cardId} />;
}
