import type { Dispatch, ReactNode, SetStateAction } from "react";
import { api } from "../../api";
import { Icon, type IconName } from "../../components/Icon";
import { MemberIdentity } from "../../components/MemberIdentity";
import { Popover } from "../../components/Popover";
import { EmojiPicker } from "../../reactions/EmojiPicker";
import type { CardDetail, Label } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { PALETTE } from "../colors";
import { fromInputValue, toInputValue } from "../dates";
import { LabelList } from "../LabelList";
import { setWatching } from "../watching";

function QuickActionPopover({ icon, label, children }: { icon: IconName; label: string; children: (close: () => void) => ReactNode }) {
  return (
    <Popover button={<><Icon name={icon} size={16} /> {label}</>} buttonClassName="button quick-action" title={label}>
      {children}
    </Popover>
  );
}

interface CardQuickActionsProps {
  card: CardDetail;
  /** Whether the board lets the user edit; an archived card is not editable but can be restored. */
  canEditBoard: boolean;
  setCard: Dispatch<SetStateAction<CardDetail>>;
  patchCard: (patch: Record<string, unknown>) => Promise<void>;
  onChooseFiles: () => void;
  onDelete: () => void;
}

/** The buttons under the card title: members, labels, dates, checklist, files, cover, watch, marker, template and archive. */
export function CardQuickActions({ card, canEditBoard, setCard, patchCard, onChooseFiles, onDelete }: CardQuickActionsProps) {
  const { kind, view, canEdit, canWatch } = useBoard();
  // An inbox card has no board's labels, members or template list, and nobody to notify.
  const isInbox = kind === "inbox";
  const attempt = useAttempt();

  const toggleLabel = (label: Label, shouldSelect: boolean) =>
    attempt(async () => {
      await (shouldSelect ? api.put(`/cards/${card.id}/labels/${label.id}`) : api.delete(`/cards/${card.id}/labels/${label.id}`));
      setCard((current) => ({ ...current, labels: shouldSelect ? [...current.labels, label] : current.labels.filter((existing) => existing.id !== label.id) }));
    });

  const toggleMember = (userId: string, shouldSelect: boolean) =>
    attempt(async () => {
      await (shouldSelect ? api.put(`/cards/${card.id}/members/${userId}`) : api.delete(`/cards/${card.id}/members/${userId}`));
      const member = view.members.find((candidate) => candidate.user_id === userId)!;
      setCard((current) => ({ ...current, members: shouldSelect ? [...current.members, member] : current.members.filter((existing) => existing.user_id !== userId) }));
    });

  const addChecklist = (title: string) =>
    attempt(async () => {
      const created = await api.post<CardDetail["checklists"][number]>(`/cards/${card.id}/checklists`, { title });
      setCard((current) => ({ ...current, checklists: [...current.checklists, created] }));
    });

  const toggleWatch = () =>
    attempt(async () => {
      await setWatching("cards", card.id, !card.watching);
      setCard((current) => ({ ...current, watching: !card.watching }));
    });

  const showLinkPreviewsAgain = () =>
    attempt(async () => {
      setCard(await api.delete<CardDetail>(`/cards/${card.id}/dismissed-link-previews`));
    });

  return (
    <div className="card-quick-actions">
      {canEdit && (
        <>
          {!isInbox && (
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
            </>
          )}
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
          <button className="button quick-action" onClick={onChooseFiles}>
            <Icon name="attachment" size={16} /> Attachment
          </button>
          <QuickActionPopover icon="image" label="Cover">
            {(closePopover) => (
              <div className="stack">
                {!view.board.show_covers && <p className="hint">Covers are hidden on this board.</p>}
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
        <Popover button={card.marker ? <>{card.marker} Marker</> : "Marker"} buttonClassName={`button quick-action ${card.marker ? "active" : ""}`} title="Marker">
          {(closePopover) => (
            <div className="stack">
              <EmojiPicker
                onPick={(emoji) => {
                  closePopover();
                  void patchCard({ marker: emoji });
                }}
              />
              {card.marker && (
                <button
                  className="button"
                  onClick={() => {
                    closePopover();
                    void patchCard({ marker: null });
                  }}
                >
                  Remove marker
                </button>
              )}
            </div>
          )}
        </Popover>
      )}
      {canEdit && !isInbox && (
        <button
          className={`button quick-action ${card.is_template ? "active" : ""}`}
          aria-pressed={card.is_template}
          title="Template cards can be copied with From template… below every list"
          onClick={() => void patchCard({ is_template: !card.is_template })}
        >
          Template
        </button>
      )}
      {canEdit && card.dismissed_link_previews.length > 0 && (
        <button className="button quick-action" title="Show the link previews that were removed from this card again" onClick={() => void showLinkPreviewsAgain()}>
          <Icon name="link" size={16} /> Show previews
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
          <button className="button quick-action danger" onClick={onDelete}>
            <Icon name="trash" size={16} /> Delete for good
          </button>
        </>
      )}
    </div>
  );
}
