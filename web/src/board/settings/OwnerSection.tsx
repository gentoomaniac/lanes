import { useState } from "react";
import { Link } from "react-router";
import { ConfirmVisibilityDialog } from "../../components/ConfirmVisibilityDialog";
import { OWNER_ONLY_NOTE, VISIBILITIES, VISIBILITY_LABELS } from "../../components/visibility";
import { teamPath } from "../../pages/settings/sections";
import type { Visibility } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { TransferBoardDialog } from "../TransferBoardDialog";
import { SettingsSection } from "./SettingsSection";

/** Who owns the board and who can read it; the owner changes visibility, template state and the owner. */
export function OwnerSection() {
  const { view, isOwner, patchBoard, reload } = useBoard();
  const attempt = useAttempt();
  // The visibility waiting for the owner's confirmation; the select keeps showing the current one meanwhile.
  const [pendingVisibility, setPendingVisibility] = useState<Visibility | null>(null);
  const [isTransferOpen, setIsTransferOpen] = useState(false);

  const changeVisibility = async (visibility: Visibility) => {
    await patchBoard({ visibility });
    setPendingVisibility(null);
  };

  const changeTemplate = (isTemplate: boolean) => attempt(() => patchBoard({ is_template: isTemplate }));

  const ownerTeam = view.teams.find((team) => team.source === "owner");
  const ownerPerson = view.members.find((member) => member.source === "owner");

  return (
    <SettingsSection title="Owner and visibility">
      <p>
        Owner:{" "}
        <strong>
          {ownerTeam ? <Link to={teamPath(ownerTeam.team_id)}>{ownerTeam.name}</Link> : ownerPerson?.name}
        </strong>
        {ownerTeam && <span className="hint"> (its owners and admins are the owner, its other members edit)</span>}
      </p>
      <label>
        Visibility
        <select
          value={view.board.visibility}
          disabled={!isOwner}
          aria-describedby={isOwner ? undefined : "owner-only-note"}
          onChange={(e) => setPendingVisibility(e.target.value as Visibility)}
        >
          {VISIBILITIES.map((option) => (
            <option key={option} value={option}>
              {VISIBILITY_LABELS[option]}
            </option>
          ))}
        </select>
      </label>
      <div className="row">
        <button className="button" disabled={!isOwner} aria-describedby={isOwner ? undefined : "owner-only-note"} onClick={() => setIsTransferOpen(true)}>
          Transfer ownership…
        </button>
      </div>
      <label className="switch-row">
        <input
          type="checkbox"
          checked={view.board.is_template}
          disabled={!isOwner}
          aria-describedby={isOwner ? undefined : "owner-only-note"}
          onChange={(e) => void changeTemplate(e.target.checked)}
        />
        Use as a template
      </label>
      <p className="hint">Everybody who can read this board can then create a board from it: a copy of its labels, lists and cards, without members, comments or files.</p>
      {!isOwner && (
        <p id="owner-only-note" className="hint">
          {OWNER_ONLY_NOTE}
        </p>
      )}
      {pendingVisibility && (
        <ConfirmVisibilityDialog board={view.board} next={pendingVisibility} onConfirm={() => changeVisibility(pendingVisibility)} onCancel={() => setPendingVisibility(null)} />
      )}
      {isTransferOpen && (
        <TransferBoardDialog boardId={view.board.id} boardTitle={view.board.title} onClose={() => setIsTransferOpen(false)} onTransferred={() => void reload()} />
      )}
    </SettingsSection>
  );
}
