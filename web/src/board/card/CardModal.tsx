import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";
import { useLocation, useNavigate, useParams } from "react-router";
import { api, errorMessage } from "../../api";
import { ApiError } from "../../httpResult";
import { newestRequestGuard } from "../../newestRequest";
import { AvatarStack } from "../../components/Avatar";
import { MemberIdentity } from "../../components/MemberIdentity";
import { Dialog } from "../../components/Dialog";
import { Icon, type IconName } from "../../components/Icon";
import { InlineEdit } from "../../components/InlineEdit";
import { Popover } from "../../components/Popover";
import { BoardContext, useAttempt, useBoard } from "../BoardContext";
import { colorValue, PALETTE } from "../colors";
import { dueState, formatDateTime, fromInputValue, toInputValue } from "../dates";
import { LabelList } from "../LabelList";
import { cardsOfList, sortedLists, toSummary, upsertCard } from "../model";
import { setWatching } from "../watching";
import type { CardDetail, Label, MoveResult } from "../../types";
import { CardAttachments, useAttachmentUploads } from "./CardAttachments";
import { CardChecklists } from "./CardChecklists";
import { CardActivity } from "./CardActivity";
import { CardDescription } from "./CardDescription";
import { CardLinks } from "./CardLinks";
import "./card.css";
import { useConfirm } from "../../components/Confirm";
import { LinkPreview } from "../LinkPreview";
import { ReactionBar } from "../../reactions/ReactionBar";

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

const DUE_LABELS = { done: "Complete", overdue: "Overdue", soon: "Due soon", later: "" };

function DueBadge({ dueAt, isComplete }: { dueAt: string; isComplete: boolean }) {
  const state = dueState(dueAt, isComplete);
  return state === "later" ? null : <span className={`badge due-${state}`}>{DUE_LABELS[state]}</span>;
}

function QuickActionPopover({ icon, label, children }: { icon: IconName; label: string; children: (close: () => void) => ReactNode }) {
  return (
    <Popover button={<><Icon name={icon} size={16} /> {label}</>} buttonClassName="button quick-action" title={label}>
      {children}
    </Popover>
  );
}

export function CardModal() {
  const { boardId, cardId } = useParams();
  const navigate = useNavigate();
  const board = useBoard();
  const { view, canEdit: canEditBoard, canWatch, setView, reload, showError, subscribe, archiveChanged } = board;
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [card, setCard] = useState<CardDetail | null>(null);
  const [loadError, setLoadError] = useState("");
  // The first load and every event refetch share one guard, like the board's in BoardPage.
  const beginCardRequest = useMemo(newestRequestGuard, []);
  const [isDraggingFiles, setIsDraggingFiles] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);
  const { uploads, uploadFiles, uploadFile } = useAttachmentUploads(card, (update) => setCard((current) => current && update(current)));

  const { search } = useLocation();
  // Keeps the filter in the URL query when the dialog closes.
  const close = useCallback(() => navigate({ pathname: `/b/${boardId}`, search }), [navigate, boardId, search]);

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
        if (event.type === "card.deleted") return closeWithNotice("This card was deleted.");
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
            if (e instanceof ApiError && e.status === 404) closeWithNotice("This card is no longer available.");
            // The refetch outdated the first load, so nothing else would show this.
            else if (!isLoaded.current) setLoadError(errorMessage(e));
          },
        );
      }),
    [subscribe, cardId, close, showError, beginCardRequest],
  );

  // Keeps the card front on the board in step with every change made in the dialog.
  useEffect(() => {
    if (!card) return;
    setView((current) => ({ ...current, cards: card.archived ? current.cards.filter((existing) => existing.id !== card.id) : upsertCard(current.cards, toSummary(card)) }));
  }, [card, setView]);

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
  const labels = view.labels.filter((label) => card.labels.some((cardLabel) => cardLabel.id === label.id));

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

  const toggleLabel = (label: Label, shouldSelect: boolean) =>
    attempt(async () => {
      await (shouldSelect ? api.put(`/cards/${card.id}/labels/${label.id}`) : api.delete(`/cards/${card.id}/labels/${label.id}`));
      setLoadedCard((current) => ({ ...current, labels: shouldSelect ? [...current.labels, label] : current.labels.filter((existing) => existing.id !== label.id) }));
    });

  const toggleMember = (userId: string, shouldSelect: boolean) =>
    attempt(async () => {
      await (shouldSelect ? api.put(`/cards/${card.id}/members/${userId}`) : api.delete(`/cards/${card.id}/members/${userId}`));
      const member = view.members.find((candidate) => candidate.user_id === userId)!;
      setLoadedCard((current) => ({ ...current, members: shouldSelect ? [...current.members, member] : current.members.filter((existing) => existing.user_id !== userId) }));
    });

  const addChecklist = (title: string) =>
    attempt(async () => {
      const created = await api.post<CardDetail["checklists"][number]>(`/cards/${card.id}/checklists`, { title });
      setLoadedCard((current) => ({ ...current, checklists: [...current.checklists, created] }));
    });

  const moveToList = (listId: string) =>
    attempt(async () => {
      const index = cardsOfList(view.cards, listId).filter((other) => other.id !== card.id).length;
      const result = await api.post<MoveResult>(`/cards/${card.id}/move`, { list_id: listId, index });
      setLoadedCard((current) => ({ ...current, list_id: listId, position: result.position }));
      if (result.renumbered || card.link_count > 0) await reload();
    });

  const toggleWatch = () =>
    attempt(async () => {
      await setWatching("cards", card.id, !card.watching);
      setLoadedCard((current) => ({ ...current, watching: !card.watching }));
    });

  const deleteCard = () =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete card?",
        message: "This deletes the card for good. This cannot be undone.",
        confirmLabel: "Delete card",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/cards/${card.id}`);
      archiveChanged();
      close();
    });

  return (
    <BoardContext.Provider value={{ ...board, canEdit }}>
      <Dialog title={card.title} onClose={close} className="card-dialog">
        {card.cover_attachment_id ? (
          <img className="card-dialog-cover-image" src={`/api/attachments/${card.cover_attachment_id}`} alt="" />
        ) : (
          card.cover_color && <div className="card-dialog-cover" style={{ background: colorValue(card.cover_color) }} />
        )}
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
              <InlineEdit label="card title" isMultiline value={card.title} isReadOnly={!canEdit} onSave={(title) => void patchCard({ title })} />
            </h2>
            <div className="card-location">
              <span className="hint">
                {view.board.title} · <strong>{list?.title}</strong>
              </span>
              {canEdit && (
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

          <div className="card-quick-actions">
            {canEdit && (
              <>
                <QuickActionPopover icon="user" label="Members">
                  {() => (
                    <ul className="picker-list">
                      {view.members.map((member) => (
                        <li key={member.user_id}>
                          <label className="picker-row">
                            <input type="checkbox" checked={card.members.some((existing) => existing.user_id === member.user_id)} onChange={(e) => void toggleMember(member.user_id, e.target.checked)} />
                            <MemberIdentity person={member} avatarSize="sm" />
                          </label>
                        </li>
                      ))}
                    </ul>
                  )}
                </QuickActionPopover>
                <QuickActionPopover icon="tag" label="Labels">
                  {() => <LabelList selectedIds={card.labels.map((label) => label.id)} onToggle={(label, shouldSelect) => void toggleLabel(label, shouldSelect)} />}
                </QuickActionPopover>
                <QuickActionPopover icon="clock" label="Dates">
                  {() => (
                    <div className="stack">
                      <label>
                        Start date
                        <input type="datetime-local" value={toInputValue(card.start_at)} onChange={(e) => void patchCard({ start_at: fromInputValue(e.target.value) })} />
                      </label>
                      <label>
                        Due date
                        <input type="datetime-local" value={toInputValue(card.due_at)} onChange={(e) => void patchCard({ due_at: fromInputValue(e.target.value) })} />
                      </label>
                    </div>
                  )}
                </QuickActionPopover>
                <QuickActionPopover icon="checklist" label="Checklist">
                  {(closePopover) => (
                    <form
                      className="stack"
                      onSubmit={(event) => {
                        event.preventDefault();
                        const title = new FormData(event.currentTarget).get("title") as string;
                        closePopover();
                        void addChecklist(title.trim());
                      }}
                    >
                      <input name="title" aria-label="Checklist title" defaultValue="Checklist" required autoFocus />
                      <button className="button primary">Add</button>
                    </form>
                  )}
                </QuickActionPopover>
                <button className="button quick-action" onClick={() => fileInput.current?.click()}>
                  <Icon name="attachment" size={16} /> Attachment
                </button>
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
                <QuickActionPopover icon="image" label="Cover">
                  {(closePopover) => (
                    <div className="stack">
                      <div className="swatches">
                        {Object.keys(PALETTE).map((name) => (
                          <button
                            key={name}
                            className={`swatch ${card.cover_color === name ? "selected" : ""}`}
                            style={{ background: PALETTE[name] }}
                            aria-label={`Cover ${name}`}
                            onClick={() => {
                              closePopover();
                              void patchCard({ cover_color: name });
                            }}
                          />
                        ))}
                      </div>
                      {card.cover_color && (
                        <button
                          className="button"
                          onClick={() => {
                            closePopover();
                            void patchCard({ cover_color: null });
                          }}
                        >
                          Remove cover
                        </button>
                      )}
                    </div>
                  )}
                </QuickActionPopover>
              </>
            )}
            {canWatch && (
              <button
                className={`button quick-action ${card.watching ? "active" : ""}`}
                aria-pressed={card.watching}
                title={card.watching ? "You are notified about changes to this card" : "Get notified about changes to this card; watching its list or the board notifies you too"}
                onClick={() => void toggleWatch()}
              >
                <Icon name="eye" size={16} /> {card.watching ? "Watching" : "Watch"}
              </button>
            )}
            {canEdit && (
              <button
                className={`button quick-action ${card.is_template ? "active" : ""}`}
                aria-pressed={card.is_template}
                title="Template cards can be copied with From template… below every list"
                onClick={() => void patchCard({ is_template: !card.is_template })}
              >
                Template
              </button>
            )}
            {canEdit && (
              <button className="button quick-action" onClick={() => void patchCard({ archived: true })}>
                <Icon name="archive" size={16} /> Archive
              </button>
            )}
            {canEditBoard && card.archived && (
              <>
                <button className="button quick-action" onClick={() => void patchCard({ archived: false })}>
                  <Icon name="archive" size={16} /> Restore
                </button>
                <button className="button quick-action danger" onClick={() => void deleteCard()}>
                  <Icon name="trash" size={16} /> Delete for good
                </button>
              </>
            )}
          </div>

          <div className="card-main">
            {(card.members.length > 0 || labels.length > 0 || card.due_at || card.start_at) && (
              <div className="card-meta">
                {card.members.length > 0 && (
                  <div>
                    <h4>Members</h4>
                    <AvatarStack people={card.members} max={8} />
                  </div>
                )}
                {labels.length > 0 && (
                  <div>
                    <h4>Labels</h4>
                    <div className="label-chips big">
                      {labels.map((label) => (
                        <span key={label.id} className="label-chip" style={{ background: colorValue(label.color) }}>
                          {label.name}
                        </span>
                      ))}
                    </div>
                  </div>
                )}
                {(card.due_at || card.start_at) && (
                  <div>
                    <h4>Dates</h4>
                    <div className="row">
                      {card.due_at && (
                        <input type="checkbox" aria-label="Due date complete" checked={card.due_complete} disabled={!canEdit} onChange={(e) => void patchCard({ due_complete: e.target.checked })} />
                      )}
                      <span>
                        {card.start_at && formatDateTime(card.start_at)}
                        {card.start_at && card.due_at && " – "}
                        {card.due_at && formatDateTime(card.due_at)}
                      </span>
                      {card.due_at && <DueBadge dueAt={card.due_at} isComplete={card.due_complete} />}
                    </div>
                  </div>
                )}
              </div>
            )}

            <ReactionBar
              path={`/cards/${card.id}`}
              reactions={card.reactions}
              canReact={canEdit}
              onChange={(reactions) => setLoadedCard((current) => ({ ...current, reactions }))}
            />

            <Section icon="description" title="Description">
              <CardDescription description={card.description} canEdit={canEdit} uploadFile={uploadFile} onSave={(description) => patchCard({ description })} />
            </Section>

            {card.link_previews.length > 0 && (
              <Section icon="link" title="Links">
                <div className="link-previews">
                  {card.link_previews.map((preview) => (
                    <LinkPreview key={preview.url} cardId={card.id} preview={preview} variant="large" />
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

            <CardLinks card={card} />

            <Section icon="comment" title="Activity">
              <CardActivity card={card} setCard={setLoadedCard} />
            </Section>
          </div>
        </div>
      </Dialog>
    </BoardContext.Provider>
  );
}
