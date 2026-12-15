import { useEffect, useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { backgroundStyle, DEFAULT_BACKGROUND } from "../backgrounds";
import type { Board, Team, Visibility } from "../types";
import { BackgroundPicker } from "./BackgroundPicker";
import { Dialog, DialogHeader } from "./Dialog";
import { VISIBILITIES, VISIBILITY_LABELS } from "./visibility";
import "./create-board.css";

interface CreateBoardDialogProps {
  /** Preselected owner; null is the personal space. */
  initialTeamId: string | null;
  onClose: () => void;
}

export function CreateBoardDialog({ initialTeamId, onClose }: CreateBoardDialogProps) {
  const navigate = useNavigate();
  const [teams, setTeams] = useState<Team[]>([]);
  const [title, setTitle] = useState("");
  const [teamId, setTeamId] = useState<string | null>(initialTeamId);
  const [visibility, setVisibility] = useState<Visibility>("members");
  const [background, setBackground] = useState(DEFAULT_BACKGROUND);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<Team[]>("/teams").then(setTeams, (e) => setError(errorMessage(e)));
  }, []);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    try {
      const board = await api.post<Board>("/boards", { title: title.trim(), owner_team_id: teamId, visibility, background });
      onClose();
      navigate(`/b/${board.id}`);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Create board" onClose={onClose}>
      <DialogHeader title="Create board" onClose={onClose} />
      <form className="dialog-body stack" onSubmit={create}>
        <div className="board-preview" style={backgroundStyle(background)}>
          <div className="board-preview-lists">
            <span />
            <span />
            <span />
          </div>
        </div>
        <fieldset>
          <legend>Background</legend>
          <BackgroundPicker value={background} onChange={setBackground} />
        </fieldset>
        <label>
          Board title
          <input value={title} onChange={(e) => setTitle(e.target.value)} required autoFocus />
        </label>
        <label>
          Owner
          <select value={teamId ?? ""} onChange={(e) => setTeamId(e.target.value || null)}>
            <option value="">Me: a personal board</option>
            {teams.map((team) => (
              <option key={team.id} value={team.id}>
                Team: {team.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          Visibility
          <select value={visibility} onChange={(e) => setVisibility(e.target.value as Visibility)}>
            {VISIBILITIES.map((option) => (
              <option key={option} value={option}>
                {VISIBILITY_LABELS[option]}
              </option>
            ))}
          </select>
        </label>
        {error && <p className="form-error">{error}</p>}
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary">Create</button>
        </div>
      </form>
    </Dialog>
  );
}
