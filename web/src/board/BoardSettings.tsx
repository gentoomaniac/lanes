import { useEffect, useRef, useState, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { api } from "../api";
import { Avatar } from "../components/Avatar";
import { BackgroundPicker } from "../components/BackgroundPicker";
import { useConfirm } from "../components/Confirm";
import { Dialog, DialogHeader } from "../components/Dialog";
import { LinkTypeEditor } from "../components/LinkTypeEditor";
import { UserSearch } from "../components/UserSearch";
import { useSession } from "../session";
import type { ArchivedItems, Board, BoardRole, CardDetail } from "../types";
import { useAttempt, useBoard } from "./BoardContext";
import { LabelList } from "./LabelList";
import { toSummary, upsertCard } from "./model";
import "./board-settings.css";

const ROLES: BoardRole[] = ["admin", "member", "observer"];

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="settings-section">
      <h3>{title}</h3>
      {children}
    </section>
  );
}

export function BoardSettings({ onClose }: { onClose: () => void }) {
  const { view, isAdmin, canEdit, setView, reload } = useBoard();
  const { user } = useSession();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const boardId = view.board.id;

  const changeBackground = (background: string) =>
    attempt(async () => {
      const updated = await api.patch<Board>(`/boards/${boardId}`, { background });
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
    });

  const photoInput = useRef<HTMLInputElement>(null);
  const uploadPhoto = (file: File) =>
    attempt(async () => {
      const updated = await api.upload<Board>(`/boards/${boardId}/background-image`, file, () => {});
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
    });

  const changeRole = (userId: string, role: string) =>
    attempt(async () => {
      await api.patch(`/boards/${boardId}/members/${userId}`, { role });
      await reload();
    });

  const addMember = (userId: string) =>
    attempt(async () => {
      await api.post(`/boards/${boardId}/members`, { user_id: userId, role: "member" });
      await reload();
    });

  const removeMember = (userId: string) =>
    attempt(async () => {
      const isSelf = userId === user?.id;
      const confirmed = await confirm({
        title: isSelf ? "Leave board?" : "Remove member?",
        message: isSelf ? "You lose access to this board." : "This member loses access to the board.",
        confirmLabel: isSelf ? "Leave board" : "Remove member",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/boards/${boardId}/members/${userId}`);
      if (isSelf && view.board.visibility !== "public") navigate("/");
      else await reload();
    });

  const archiveBoard = () =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Archive board?",
        message: "It disappears from your boards.",
        confirmLabel: "Archive board",
      });
      if (!confirmed) return;
      await api.patch(`/boards/${boardId}`, { archived: true });
      navigate("/");
    });

  const deleteBoard = () =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete board?",
        message: "This deletes the board with all its lists and cards for good.",
        confirmLabel: "Delete board",
        danger: true,
        requireText: view.board.title,
      });
      if (!confirmed) return;
      await api.delete(`/boards/${boardId}`);
      navigate("/");
    });

  return (
    <Dialog title="Board settings" onClose={onClose} className="settings-dialog">
      <DialogHeader title="Board settings" onClose={onClose} />
      <div className="dialog-body stack">
        {isAdmin && (
          <Section title="Background">
            <BackgroundPicker value={view.board.background} onChange={(background) => void changeBackground(background)} />
            <div className="row photo-upload">
              <button className="button" onClick={() => photoInput.current?.click()}>
                Upload photo
              </button>
              <input
                ref={photoInput}
                type="file"
                accept="image/png,image/jpeg,image/gif,image/webp"
                hidden
                aria-label="Upload background photo"
                onChange={(event) => {
                  const file = event.target.files?.[0];
                  event.target.value = "";
                  if (file) void uploadPhoto(file);
                }}
              />
            </div>
          </Section>
        )}

        <Section title={`Members (${view.members.length})`}>
          <ul className="member-list">
            {view.members.map((member) => (
              <li key={member.user_id} className="member-row">
                <Avatar name={member.name} color={member.avatar_color} size="sm" />
                <span className="member-name">
                  {member.name}
                  {member.user_id === user?.id && " (you)"}
                  {member.source === "team" && <span className="hint"> via team</span>}
                </span>
                {isAdmin && member.source === "board" ? (
                  <select aria-label={`Role of ${member.name}`} value={member.role} onChange={(e) => void changeRole(member.user_id, e.target.value)}>
                    {ROLES.map((role) => (
                      <option key={role} value={role}>
                        {role}
                      </option>
                    ))}
                  </select>
                ) : (
                  <span className="role-badge">{member.role}</span>
                )}
                {member.source === "board" && (isAdmin || member.user_id === user?.id) && (
                  <button className="button" onClick={() => void removeMember(member.user_id)}>
                    {member.user_id === user?.id ? "Leave" : "Remove"}
                  </button>
                )}
              </li>
            ))}
          </ul>
          {isAdmin && <UserSearch excludedUserIds={view.members.map((member) => member.user_id)} onPick={(picked) => void addMember(picked.id)} />}
        </Section>

        <Section title="Labels">
          <LabelList />
        </Section>

        {canEdit && (
          <Section title="Link types of this board">
            <p className="hint">Only cards of this board can be linked with these. The global types are set by instance admins.</p>
            <LinkTypeEditor boardId={boardId} />
          </Section>
        )}

        <ArchivedSection />

        {isAdmin && (
          <Section title="Danger zone">
            <div className="row">
              <button className="button" onClick={() => void archiveBoard()}>
                Archive board
              </button>
              <button className="button danger" onClick={() => void deleteBoard()}>
                Delete board
              </button>
            </div>
          </Section>
        )}
      </div>
    </Dialog>
  );
}

function ArchivedSection() {
  const { view, canEdit, setView } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [archived, setArchived] = useState<ArchivedItems | null>(null);

  useEffect(() => {
    api.get<ArchivedItems>(`/boards/${view.board.id}/archived`).then(setArchived);
  }, [view.board.id]);

  const restoreList = (listId: string) =>
    attempt(async () => {
      const restored = await api.patch<ArchivedItems["lists"][number]>(`/lists/${listId}`, { archived: false });
      setArchived((current) => current && { ...current, lists: current.lists.filter((list) => list.id !== listId) });
      setView((current) => ({ ...current, lists: [...current.lists, restored] }));
    });

  const deleteList = (list: ArchivedItems["lists"][number]) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete list?",
        message: `This deletes the list "${list.title}" and all its cards for good.`,
        confirmLabel: "Delete list",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/lists/${list.id}`);
      setArchived((current) => current && { ...current, lists: current.lists.filter((other) => other.id !== list.id), cards: current.cards.filter((card) => card.list_id !== list.id) });
    });

  const restoreCard = (cardId: string) =>
    attempt(async () => {
      const restored = await api.patch<CardDetail>(`/cards/${cardId}`, { archived: false });
      setArchived((current) => current && { ...current, cards: current.cards.filter((card) => card.id !== cardId) });
      setView((current) => ({ ...current, cards: upsertCard(current.cards, toSummary(restored)) }));
    });

  const deleteCard = (cardId: string) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete card?",
        message: "This deletes the card for good.",
        confirmLabel: "Delete card",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/cards/${cardId}`);
      setArchived((current) => current && { ...current, cards: current.cards.filter((card) => card.id !== cardId) });
    });

  return (
    <Section title="Archived items">
      {!archived ? (
        <p className="hint">Loading…</p>
      ) : archived.lists.length + archived.cards.length === 0 ? (
        <p className="hint">Nothing is archived.</p>
      ) : (
        <ul className="archived-list">
          {archived.lists.map((list) => (
            <li key={list.id} className="archived-row">
              <span className="archived-title">
                <span className="role-badge">List</span> {list.title}
              </span>
              {canEdit && (
                <>
                  <button className="button" onClick={() => void restoreList(list.id)}>
                    Restore
                  </button>
                  <button className="button danger" onClick={() => void deleteList(list)}>
                    Delete
                  </button>
                </>
              )}
            </li>
          ))}
          {archived.cards.map((card) => (
            <li key={card.id} className="archived-row">
              <span className="archived-title">
                <span className="role-badge">Card</span> {card.title}
              </span>
              {canEdit && (
                <>
                  <button className="button" onClick={() => void restoreCard(card.id)}>
                    Restore
                  </button>
                  {card.archived && (
                    <button className="button danger" onClick={() => void deleteCard(card.id)}>
                      Delete
                    </button>
                  )}
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}
