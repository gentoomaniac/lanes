import { useEffect, useState, type DragEvent } from "react";
import { useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { UserSearch } from "../components/UserSearch";
import { useSession } from "../session";
import type { Board, Team, TrelloPreview, User } from "../types";
import "./import-trello.css";

/** Value of the "Someone else" option, which opens a user search instead of picking a user. */
const SEARCH_OPTION = "__search";

/** A Lanes user offered for a Trello member; suggestions come without an email. */
type Candidate = Pick<User, "id" | "name" | "avatar_color"> & { email?: string };

/** Trello member id to chosen Lanes user id ("" skips the member). */
type Mapping = Record<string, string>;

export function ImportTrelloPage() {
  const navigate = useNavigate();
  const { user: me } = useSession();
  const [file, setFile] = useState<File | null>(null);
  const [preview, setPreview] = useState<TrelloPreview | null>(null);
  const [isDragging, setIsDragging] = useState(false);
  const [teams, setTeams] = useState<Team[]>([]);
  const [teamId, setTeamId] = useState("");
  const [isExternal, setIsExternal] = useState(false);
  const [mapping, setMapping] = useState<Mapping>({});
  // Users offered in the dropdowns besides the suggestions: the importer and those found by search.
  const [searchedUsers, setSearchedUsers] = useState<User[]>([]);
  const [searchingFor, setSearchingFor] = useState<string | null>(null);
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<Team[]>("/teams").then(setTeams, (e) => setError(errorMessage(e)));
  }, []);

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
      setIsExternal(false);
      setSearchedUsers([]);
      // Preselect the only suggestion; with several the choice is left to the user.
      setMapping(Object.fromEntries(result.members.map((member) => [member.id, member.suggestions.length === 1 ? member.suggestions[0].id : ""])));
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
      form.append("options", JSON.stringify({ team_id: teamId || null, external: isExternal, mapping: nullIfSkipped(mapping) }));
      form.append("file", file);
      const board = await api.post<Board>("/import/trello", form);
      navigate(`/b/${board.id}`);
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

  const optionsFor = (suggestions: Candidate[]): Candidate[] => {
    const offered: Candidate[] = me ? [me, ...suggestions, ...searchedUsers] : [...suggestions, ...searchedUsers];
    return offered.filter((user, index) => offered.findIndex((other) => other.id === user.id) === index);
  };

  return (
    <main className="page import-page">
      <h1>Import from Trello</h1>

      <section className="home-section">
        <h2>1. Export the board in Trello</h2>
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
        {error && <p className="form-error" role="alert">{error}</p>}
      </section>

      {preview && (
        <>
          <section className="home-section">
            <h2>2. Check what will be imported</h2>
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
            <h2>3. Map the people</h2>
            <p className="hint">
              Trello exports have no email addresses, so match people by hand. Mapped people become members of the board and of their cards; their comments keep their name.
              Comments of everybody else are imported under you, with their Trello name in front.
            </p>
            {preview.members.length === 0 ? (
              <p className="hint">The board has no members.</p>
            ) : (
              <table className="import-members">
                <thead>
                  <tr>
                    <th>In Trello</th>
                    <th>In Lanes</th>
                  </tr>
                </thead>
                <tbody>
                  {preview.members.map((member) => (
                    <tr key={member.id}>
                      <td>
                        {member.full_name || member.username}
                        {member.full_name && member.username && <span className="hint"> @{member.username}</span>}
                      </td>
                      <td>
                        <select
                          aria-label={`Lanes user for ${member.full_name || member.username}`}
                          value={mapping[member.id] ?? ""}
                          onChange={(event) => {
                            if (event.target.value === SEARCH_OPTION) setSearchingFor(member.id);
                            else setMapping({ ...mapping, [member.id]: event.target.value });
                          }}
                        >
                          <option value="">Skip (do not map)</option>
                          {optionsFor(member.suggestions).map((user) => (
                            <option key={user.id} value={user.id}>
                              {user.email ? `${user.name} (${user.email})` : user.name}
                            </option>
                          ))}
                          <option value={SEARCH_OPTION}>Someone else…</option>
                        </select>
                        {searchingFor === member.id && (
                          <UserSearch
                            excludedUserIds={[]}
                            onPick={(picked) => {
                              setSearchedUsers([...searchedUsers, picked]);
                              setMapping({ ...mapping, [member.id]: picked.id });
                              setSearchingFor(null);
                            }}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </section>

          <section className="home-section import-target">
            <h2>4. Choose where it goes</h2>
            <label>
              Owner
              <select value={teamId} onChange={(event) => setTeamId(event.target.value)}>
                <option value="">Personal (just me and the people mapped above)</option>
                {teams.map((team) => (
                  <option key={team.id} value={team.id}>
                    Team: {team.name}
                  </option>
                ))}
              </select>
            </label>
            {teamId && <p className="hint">Everybody you mapped must be a member of the team. The board is visible to the whole team.</p>}
            <label className="import-checkbox">
              <input type="checkbox" checked={isExternal} onChange={(event) => setIsExternal(event.target.checked)} />
              <span>Make the board external: anyone with the link can read it</span>
            </label>
            {preview.is_public && !isExternal && <p className="hint">The board was public in Trello; it is not external here unless you tick this.</p>}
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

/** The API takes null for people that are not mapped. */
function nullIfSkipped(mapping: Mapping): Record<string, string | null> {
  return Object.fromEntries(Object.entries(mapping).map(([trelloId, userId]) => [trelloId, userId || null]));
}
