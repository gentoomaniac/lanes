import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { teamPath } from "../pages/settings/sections";
import type { Team } from "../types";
import { Dialog, DialogHeader } from "./Dialog";
import { FormError } from "./FormError";
import { onSubmitShortcut } from "./submitShortcut";

export function CreateTeamDialog({ onClose }: { onClose: () => void }) {
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [error, setError] = useState("");

  const create = async (event: FormEvent) => {
    event.preventDefault();
    try {
      const team = await api.post<Team>("/teams", { name: name.trim(), description: description.trim() });
      onClose();
      navigate(teamPath(team.id));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Create team" onClose={onClose}>
      <DialogHeader title="Create team" onClose={onClose} />
      <form className="dialog-body stack" onSubmit={create}>
        <label>
          Team name
          <input value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
        </label>
        <label>
          Description (optional)
          <textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} onKeyDown={onSubmitShortcut((event) => event.currentTarget.form?.requestSubmit())} />
        </label>
        <FormError message={error} />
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
