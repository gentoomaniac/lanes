import { useState, type DragEvent } from "react";
import { Link, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { FormError } from "../components/FormError";
import { nullIfSkipped, suggestedMapping, TrelloMemberMapping, type MemberMapping } from "../components/TrelloMemberMapping";
import { VISIBILITIES, VISIBILITY_LABELS } from "../components/visibility";
import type { Team, TrelloImportResult, TrelloPreview, Visibility } from "../types";
import { useLoad } from "../useLoad";
import { boardPath } from "../board/paths";
import { TrelloAccountImport } from "./TrelloAccountImport";
import "./import-trello.css";

export function ImportTrelloPage() {
  const navigate = useNavigate();
  const [file, setFile] = useState<File | null>(null);
  const [preview, setPreview] = useState<TrelloPreview | null>(null);
  const [isDragging, setIsDragging] = useState(false);
  const { data: teams, error: teamsError } = useLoad<Team[]>("/teams", []);
  const [teamId, setTeamId] = useState("");
  const [visibility, setVisibility] = useState<Visibility>("members");
  const [mapping, setMapping] = useState<MemberMapping>({});
  // The result of an import that has notes to show before the person opens the board.
  const [imported, setImported] = useState<TrelloImportResult | null>(null);
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState("");

  const chooseFile = async (chosen: File | undefined) => {
    if (!chosen) return;
    setError("");
    setIsBusy(true);
    try {
      const form = new FormData();
      form.append("file", chosen);
      const result = await api.post<TrelloPreview>("/import/trello/preview", form);
      setFile(chosen);
      setPreview(result);
      setVisibility("members");
      setMapping(suggestedMapping(result.members));
    } catch (e) {
      setFile(null);
      setPreview(null);
      setError(errorMessage(e));
    } finally {
      setIsBusy(false);
    }
  };

  const importBoard = async () => {
    if (!file) return;
    setError("");
    setIsBusy(true);
    try {
      const form = new FormData();
      form.append("options", JSON.stringify({ owner_team_id: teamId || null, visibility, mapping: nullIfSkipped(mapping) }));
      form.append("file", file);
      const result = await api.post<TrelloImportResult>("/import/trello", form);
      if (result.warnings.length === 0) {
        navigate(boardPath(result.board, "owner"));
        return;
      }
      setImported(result);
      setIsBusy(false);
    } catch (e) {
      setError(errorMessage(e));
      setIsBusy(false);
    }
  };

  const drop = (event: DragEvent) => {
    event.preventDefault();
    setIsDragging(false);
    void chooseFile(event.dataTransfer.files[0]);
  };

  if (imported) {
    return (
      <main className="page import-page">
        <h1>Import from Trello</h1>
        <section className="home-section">
          <p>
            <Link to={boardPath(imported.board, "owner")}>{imported.board.title}</Link> was imported, with {imported.warnings.length === 1 ? "1 note" : `${imported.warnings.length} notes`}:
          </p>
          <ul className="import-warnings">
            {imported.warnings.map((warning) => (
              <li key={warning}>{warning}</li>
            ))}
          </ul>
        </section>
      </main>
    );
  }

  return (
    <main className="page import-page">
      <h1>Import from Trello</h1>

      <TrelloAccountImport />

      <section className="home-section">
        <h2>Or import one board from a file</h2>
        <h3>1. Export it in Trello</h3>
        <ol className="import-steps">
          <li>Open the board in Trello and choose <em>Show menu</em>, then <em>Print, export and share</em>.</li>
          <li>
            Choose <em>Export as JSON</em> and save the file.
          </li>
          <li>Select it below. Nothing is sent to Trello, and no Trello login is needed.</li>
        </ol>
        <label
          className={`import-drop${isDragging ? " is-dragging" : ""}`}
          onDragOver={(event) => {
            event.preventDefault();
            setIsDragging(true);
          }}
          onDragLeave={() => setIsDragging(false)}
          onDrop={drop}
        >
          <span>{file ? file.name : "Drop the exported .json file here, or click to choose it"}</span>
          <input type="file" accept=".json,application/json" disabled={isBusy} onChange={(event) => void chooseFile(event.target.files?.[0])} />
        </label>
        <FormError message={error || teamsError} role="alert" />
      </section>

      {preview && (
        <>
          <section className="home-section">
            <h3>2. Check what will be imported</h3>
            <p>
              <strong>{preview.board_name}</strong>: {preview.summary.lists} lists, {preview.summary.cards} cards ({preview.summary.archived_cards} archived),{" "}
              {preview.summary.labels} labels, {preview.summary.checklists} checklists with {preview.summary.checklist_items} items, {preview.summary.comments} comments.
            </p>
            {preview.warnings.length > 0 && (
              <ul className="import-warnings">
                {preview.warnings.map((warning) => (
                  <li key={warning}>{warning}</li>
                ))}
              </ul>
            )}
          </section>

          <section className="home-section">
            <h3>3. Map the people</h3>
            <p className="hint">
              Trello exports have no email addresses, so match people by hand. Mapped people become members of the board and of their cards; their comments keep their name.
              Comments of everybody else are imported under you, with their Trello name in front.
            </p>
            <TrelloMemberMapping members={preview.members} mapping={mapping} onChange={setMapping} />
          </section>

          <section className="home-section import-target">
            <h3>4. Choose where it goes</h3>
            <label>
              Owner
              <select value={teamId} onChange={(event) => setTeamId(event.target.value)}>
                <option value="">Me (the people mapped above join as editors)</option>
                {teams.map((team) => (
                  <option key={team.id} value={team.id}>
                    Team: {team.name}
                  </option>
                ))}
              </select>
            </label>
            {teamId && <p className="hint">Everybody you mapped must be a member of the team. The whole team can edit the board.</p>}
            <label>
              Visibility
              <select value={visibility} onChange={(event) => setVisibility(event.target.value as Visibility)}>
                {VISIBILITIES.map((option) => (
                  <option key={option} value={option}>
                    {VISIBILITY_LABELS[option]}
                  </option>
                ))}
              </select>
            </label>
            {preview.is_public && visibility === "members" && <p className="hint">The board was public in Trello; it is only visible to its members here unless you choose another visibility.</p>}
            <div className="import-actions">
              <button className="button primary" onClick={() => void importBoard()} disabled={isBusy}>
                Import board
              </button>
              {isBusy && <progress aria-label="Importing" />}
            </div>
          </section>
        </>
      )}
    </main>
  );
}
