import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { Dialog, DialogHeader } from "../components/Dialog";
import { FormError } from "../components/FormError";
import { UserSearch } from "../components/UserSearch";
import type { Team, User } from "../types";

interface TransferBoardDialogProps {
  boardId: string;
  boardTitle: string;
  onClose: () => void;
  /** Called after the board was handed over. */
  onTransferred: () => void;
}

type Target = { kind: "user"; user: User } | { kind: "team"; team: Team };

/** Hands the board to another account or to one of the owner's teams. */
export function TransferBoardDialog({ boardId, boardTitle, onClose, onTransferred }: TransferBoardDialogProps) {
  const [teams, setTeams] = useState<Team[]>([]);
  const [target, setTarget] = useState<Target | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<Team[]>("/teams").then(setTeams, (e) => setError(errorMessage(e)));
  }, []);

  const transfer = async () => {
    if (!target) return;
    try {
      await api.post(`/boards/${boardId}/transfer`, target.kind === "user" ? { user_id: target.user.id } : { team_id: target.team.id });
      onTransferred();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Transfer board" onClose={onClose}>
      <DialogHeader title="Transfer board" onClose={onClose} />
      <div className="dialog-body stack">
        <p>
          Hand “{boardTitle}” to someone else. The new owner can delete the board, change its visibility and transfer it again. You stay on the board as an editor.
        </p>
        <label>
          To a team of yours
          <select
            value={target?.kind === "team" ? target.team.id : ""}
            onChange={(e) => {
              const team = teams.find((candidate) => candidate.id === e.target.value);
              setTarget(team ? { kind: "team", team } : null);
            }}
          >
            <option value="">Choose a team…</option>
            {teams.map((team) => (
              <option key={team.id} value={team.id}>
                {team.name}
              </option>
            ))}
          </select>
        </label>
        <div>
          <p className="hint">Or to a person:</p>
          <UserSearch excludedUserIds={[]} isPeopleOnly onPick={(user) => setTarget({ kind: "user", user })} />
        </div>
        {target && (
          <p role="status">
            New owner: <strong>{target.kind === "user" ? target.user.name : target.team.name}</strong>
          </p>
        )}
        <FormError message={error} role="alert" />
        <div className="dialog-footer">
          <button className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button danger" disabled={!target} onClick={() => void transfer()}>
            Transfer
          </button>
        </div>
      </div>
    </Dialog>
  );
}
