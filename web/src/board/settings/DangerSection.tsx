import { useNavigate } from "react-router";
import { api } from "../../api";
import { useConfirm } from "../../components/Confirm";
import { OWNER_ONLY_NOTE } from "../../components/visibility";
import { useAttempt, useBoard } from "../BoardContext";
import { SettingsSection } from "./SettingsSection";

/** Archiving and deleting the whole board. */
export function DangerSection() {
  const { view, isOwner, canEdit } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const boardId = view.board.id;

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
    <SettingsSection title="Danger zone">
      <div className="row">
        <button className="button" disabled={!canEdit} aria-describedby={canEdit ? undefined : "owner-only-delete-note"} onClick={() => void archiveBoard()}>
          Archive board
        </button>
        <button className="button danger" disabled={!isOwner} aria-describedby={isOwner ? undefined : "owner-only-delete-note"} onClick={() => void deleteBoard()}>
          Delete board
        </button>
      </div>
      {!isOwner && (
        <p id="owner-only-delete-note" className="hint">
          {canEdit ? OWNER_ONLY_NOTE : "Only editors can archive the board and only the board owner can delete it"}
        </p>
      )}
    </SettingsSection>
  );
}
