import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../api";
import { ApiError } from "../httpResult";
import { nullIfSkipped, suggestedMapping, TrelloMemberMapping, type MemberMapping } from "../components/TrelloMemberMapping";
import type { Team, TrelloAccount, TrelloBoard, TrelloImport, TrelloImportBoard, TrelloMember } from "../types";
import { trelloAuthorizeUrl, trelloManualTokenUrl } from "./TrelloConnectPage";

const POLL_MS = 1500;
/** The server refuses more boards than this in one import. */
const MAX_BOARDS = 50;
/** A finished import is shown on the page for this long. */
const SUMMARY_VISIBLE_MS = 60 * 60 * 1000;
const NO_WORKSPACE = "none";

/** What the person decided for one Trello board; teamId "" is a personal board. */
interface Choice {
  isSelected: boolean;
  teamId: string;
}

/** Import of a whole Trello account: connect, choose boards and people, watch the job. */
export function TrelloAccountImport() {
  const [account, setAccount] = useState<TrelloAccount | null>(null);
  const [teams, setTeams] = useState<Team[]>([]);
  const [boards, setBoards] = useState<TrelloBoard[] | null>(null);
  const [choices, setChoices] = useState<Record<string, Choice>>({});
  const [members, setMembers] = useState<TrelloMember[] | null>(null);
  const [mapping, setMapping] = useState<MemberMapping>({});
  const [importView, setImportView] = useState<TrelloImport | null>(null);
  const [pastedKey, setPastedKey] = useState("");
  const [pastedToken, setPastedToken] = useState("");
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState("");

  const loadAccount = () => api.get<TrelloAccount>("/import/trello/account").then(setAccount);

  useEffect(() => {
    api.get<Team[]>("/teams").then(setTeams, () => setTeams([]));
    api.get<TrelloImport | null>("/import/trello/imports/latest").then((latest) => {
      if (!latest) return;
      const isRecent = latest.finished_at === null || Date.now() - new Date(latest.finished_at).getTime() < SUMMARY_VISIBLE_MS;
      if (isRecent) setImportView(latest);
    }, (e) => setError(errorMessage(e)));
    loadAccount().catch((e) => setError(errorMessage(e)));
  }, []);

  const importId = importView?.id;
  // A queued import counts as running: it starts when a worker is free.
  const isRunning = importView?.status === "running" || importView?.status === "queued";
  useEffect(() => {
    if (!importId || !isRunning) return;
    const timer = setInterval(() => {
      api.get<TrelloImport>(`/import/trello/imports/${importId}`).then((view) => {
        setImportView(view);
        if (view.status !== "running" && view.status !== "queued") void loadAccount(); // the token is gone now
      }, (e) => setError(errorMessage(e)));
    }, POLL_MS);
    return () => clearInterval(timer);
  }, [importId, isRunning]);

  const isConnected = account?.connected === true;
  useEffect(() => {
    if (!isConnected || isRunning) return;
    api.get<TrelloBoard[]>("/import/trello/boards").then(
      (listed) => {
        setBoards(listed);
        // Boards that are imported already, and closed ones, are skipped unless ticked.
        setChoices(Object.fromEntries(listed.map((board) => [board.id, { isSelected: !board.imported_board_id && !board.closed, teamId: "" }])));
      },
      (e) => {
        setError(errorMessage(e));
        if (e instanceof ApiError && e.status === 409) void loadAccount();
      },
    );
  }, [isConnected, isRunning]);

  const attempt = async (action: () => Promise<void>) => {
    setError("");
    setIsBusy(true);
    try {
      await action();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsBusy(false);
    }
  };

  const connectWithPastedToken = () =>
    attempt(async () => {
      setAccount(await api.put<TrelloAccount>("/import/trello/connection", { api_key: pastedKey.trim(), token: pastedToken.trim() }));
      setPastedToken("");
    });

  const startAuthorizing = (apiKey: string) =>
    attempt(async () => {
      const { state } = await api.post<{ state: string }>("/import/trello/connect-state");
      window.location.assign(trelloAuthorizeUrl(apiKey, state));
    });

  const cancelImport = (view: TrelloImport) =>
    attempt(async () => {
      setImportView(await api.post<TrelloImport>(`/import/trello/imports/${view.id}/cancel`));
    });

  const disconnect = () =>
    attempt(async () => {
      await api.delete("/import/trello/connection");
      setBoards(null);
      setMembers(null);
      await loadAccount();
    });

  const selectedBoards = (boards ?? []).filter((board) => choices[board.id]?.isSelected);

  const chooseMembers = () =>
    attempt(async () => {
      const found = await api.post<TrelloMember[]>("/import/trello/members", { board_ids: selectedBoards.map((board) => board.id) });
      setMembers(found);
      setMapping(suggestedMapping(found));
    });

  const startImport = () =>
    attempt(async () => {
      const started = await api.post<TrelloImport>("/import/trello/imports", {
        boards: selectedBoards.map((board) => ({ trello_id: board.id, name: board.name, team_id: choices[board.id].teamId || null })),
        mapping: nullIfSkipped(mapping),
      });
      setMembers(null);
      setImportView(started);
    });

  if (!account) return error ? <p className="form-error" role="alert">{error}</p> : null;

  return (
    <section className="home-section trello-account">
      <h2>Import your Trello account</h2>
      {error && <p className="form-error" role="alert">{error}</p>}

      {importView && <ImportProgress view={importView} teams={teams} connectionExpiresAt={account.expires_at} isBusy={isBusy} onCancel={() => void cancelImport(importView)} onDismiss={() => setImportView(null)} />}

      {!importView && !isConnected && (
        <ConnectForm
          apiKey={account.api_key}
          pastedKey={pastedKey}
          pastedToken={pastedToken}
          isBusy={isBusy}
          onKeyChange={setPastedKey}
          onTokenChange={setPastedToken}
          onSubmit={() => void connectWithPastedToken()}
          onAuthorize={() => void startAuthorizing(account.api_key)}
        />
      )}

      {!importView && isConnected && (
        <>
          <p className="trello-connection">
            Connected to Trello as <strong>@{account.trello_username}</strong>
            {account.expires_at && <span className="hint"> until {new Date(account.expires_at).toLocaleTimeString()}</span>}
            <button className="button" onClick={() => void disconnect()} disabled={isBusy}>
              Disconnect
            </button>
          </p>
          {!boards ? (
            <p className="hint">Loading your boards…</p>
          ) : (
            <BoardPicker boards={boards} teams={teams} choices={choices} onChange={setChoices} />
          )}
          {boards && !members && (
            <div className="import-actions">
              <button className="button primary" onClick={() => void chooseMembers()} disabled={isBusy || selectedBoards.length === 0 || selectedBoards.length > MAX_BOARDS}>
                Next: map the people ({selectedBoards.length} {selectedBoards.length === 1 ? "board" : "boards"})
              </button>
              {selectedBoards.length > MAX_BOARDS && <span className="form-error">At most {MAX_BOARDS} boards per import.</span>}
            </div>
          )}
          {members && (
            <>
              <h3>Map the people</h3>
              <p className="hint">
                One mapping serves all chosen boards. Mapped people become members of the boards and of their cards; comments of everybody else are imported under you, with their Trello name in
                front.
              </p>
              <TrelloMemberMapping members={members} mapping={mapping} onChange={setMapping} />
              <div className="import-actions">
                <button className="button primary" onClick={() => void startImport()} disabled={isBusy}>
                  Import {selectedBoards.length} {selectedBoards.length === 1 ? "board" : "boards"}
                </button>
              </div>
            </>
          )}
        </>
      )}
    </section>
  );
}

interface ConnectFormProps {
  /** The instance's key; empty when people bring their own. */
  apiKey: string;
  pastedKey: string;
  pastedToken: string;
  isBusy: boolean;
  onKeyChange: (value: string) => void;
  onTokenChange: (value: string) => void;
  onSubmit: () => void;
  onAuthorize: () => void;
}

function ConnectForm({ apiKey, pastedKey, pastedToken, isBusy, onKeyChange, onTokenChange, onSubmit, onAuthorize }: ConnectFormProps) {
  if (apiKey) {
    return (
      <>
        <p>Log in to Trello and pick which of your boards to import. Lanes only gets read access, for one hour, and forgets the token when the import is over.</p>
        <button className="button primary" onClick={onAuthorize} disabled={isBusy}>
          Connect Trello account
        </button>
      </>
    );
  }
  return (
    <form
      className="trello-paste"
      onSubmit={(event) => {
        event.preventDefault();
        onSubmit();
      }}
    >
      <p>
        This server has no Trello API key, so bring your own. Lanes keeps the key and token for one hour and forgets them when the import is over. (An instance admin can
        set a key once under Server settings → Integrations; then everyone just clicks "Connect Trello account".)
      </p>
      <ol className="trello-steps">
        <li>
          Open{" "}
          <a href="https://trello.com/power-ups/admin" target="_blank" rel="noreferrer">
            trello.com/power-ups/admin
          </a>{" "}
          and create a Power-Up: any name, one of your workspaces, and any address as "Iframe connector URL" (for example this Lanes address).
        </li>
        <li>
          In the Power-Up, open the <em>API key</em> tab, click <em>Generate a new API key</em> and paste the key here.
        </li>
        <li>Click "Get a token", allow read access on the Trello page that opens, and paste the token it shows here.</li>
      </ol>
      <label>
        API key
        <input value={pastedKey} onChange={(event) => onKeyChange(event.target.value)} autoComplete="off" spellCheck={false} required />
      </label>
      <p>
        <a
          className={`button${pastedKey.trim() ? "" : " disabled"}`}
          href={pastedKey.trim() ? trelloManualTokenUrl(pastedKey.trim()) : undefined}
          target="_blank"
          rel="noreferrer"
          role="link"
          aria-disabled={!pastedKey.trim()}
        >
          Get a token
        </a>
      </p>
      <label>
        Token
        <input type="password" value={pastedToken} onChange={(event) => onTokenChange(event.target.value)} autoComplete="off" spellCheck={false} required />
      </label>
      <div className="import-actions">
        <button className="button primary" type="submit" disabled={isBusy}>
          Connect
        </button>
      </div>
    </form>
  );
}

interface BoardPickerProps {
  boards: TrelloBoard[];
  teams: Team[];
  choices: Record<string, Choice>;
  onChange: (choices: Record<string, Choice>) => void;
}

function BoardPicker({ boards, teams, choices, onChange }: BoardPickerProps) {
  const workspaces = [...boards.reduce((groups, board) => {
    const key = board.workspace_id ?? NO_WORKSPACE;
    return groups.set(key, [...(groups.get(key) ?? []), board]);
  }, new Map<string, TrelloBoard[]>())];
  const importable = boards.filter((board) => !board.imported_board_id);
  const areAllSelected = importable.length > 0 && importable.every((board) => choices[board.id]?.isSelected);

  const change = (board: TrelloBoard, change: Partial<Choice>) => onChange({ ...choices, [board.id]: { ...choices[board.id], ...change } });
  const changeMany = (some: TrelloBoard[], change: Partial<Choice>) =>
    onChange({ ...choices, ...Object.fromEntries(some.map((board) => [board.id, { ...choices[board.id], ...change }])) });

  if (boards.length === 0) return <p className="hint">This Trello account has no boards.</p>;
  return (
    <div className="trello-boards">
      <label className="import-checkbox trello-select-all">
        <input type="checkbox" checked={areAllSelected} onChange={(event) => changeMany(importable, { isSelected: event.target.checked })} />
        <span>Select all (boards imported before are skipped)</span>
      </label>
      {workspaces.map(([workspaceId, workspaceBoards]) => (
        <fieldset key={workspaceId} className="trello-workspace">
          <legend>{workspaceBoards[0].workspace_name ?? "Boards without a workspace"}</legend>
          <label className="trello-workspace-team">
            Put all boards of this workspace in
            <select aria-label="Team for all boards of the workspace" value="" onChange={(event) => changeMany(workspaceBoards, { teamId: event.target.value === "personal" ? "" : event.target.value })}>
              <option value="" disabled>
                Choose…
              </option>
              <option value="personal">Personal</option>
              {teams.map((team) => (
                <option key={team.id} value={team.id}>
                  Team: {team.name}
                </option>
              ))}
            </select>
          </label>
          <ul>
            {workspaceBoards.map((board) => (
              <li key={board.id} className="trello-board-row">
                <label className="import-checkbox">
                  <input type="checkbox" checked={choices[board.id]?.isSelected ?? false} onChange={(event) => change(board, { isSelected: event.target.checked })} />
                  <span className="trello-board-name">{board.name}</span>
                </label>
                {board.closed && <span className="trello-tag">closed</span>}
                {board.imported_board_id && (
                  <Link className="trello-tag is-imported" to={`/b/${board.imported_board_id}`}>
                    imported already
                  </Link>
                )}
                <span className="hint trello-activity">{board.last_activity ? `active ${new Date(board.last_activity).toLocaleDateString()}` : ""}</span>
                <select aria-label={`Where ${board.name} goes`} value={choices[board.id]?.teamId ?? ""} onChange={(event) => change(board, { teamId: event.target.value })}>
                  <option value="">Personal</option>
                  {teams.map((team) => (
                    <option key={team.id} value={team.id}>
                      Team: {team.name}
                    </option>
                  ))}
                </select>
              </li>
            ))}
          </ul>
        </fieldset>
      ))}
    </div>
  );
}

interface ImportProgressProps {
  view: TrelloImport;
  teams: Team[];
  /** When the stored Trello token expires; a queued import that has not started by then fails. */
  connectionExpiresAt?: string;
  isBusy: boolean;
  onCancel: () => void;
  onDismiss: () => void;
}

function ImportProgress({ view, teams, connectionExpiresAt, isBusy, onCancel, onDismiss }: ImportProgressProps) {
  const isActive = view.status === "running" || view.status === "queued";
  const teamName = (teamId: string | null) => teams.find((team) => team.id === teamId)?.name;
  const stateText = (board: TrelloImportBoard) => {
    if (board.state === "done") return `${board.cards} cards, ${board.files} files`;
    if (board.state === "failed") return "Failed";
    if (board.state === "running") return "Importing…";
    return isActive ? "Waiting" : "Skipped";
  };
  return (
    <div className="trello-progress" aria-live="polite">
      {view.status === "queued" && (
        <p>
          Waiting for its turn: {view.queue_position === 1 ? "this import starts next" : `${view.queue_position} imports are ahead, this one is number ${view.queue_position}`}. Other imports are running on this server.
          {connectionExpiresAt && ` Your Trello connection lasts until ${new Date(connectionExpiresAt).toLocaleTimeString()}: if the import has not started by then, connect again.`}
        </p>
      )}
      {view.status === "running" && (
        <p>
          Importing board {Math.min(view.boards_done + 1, view.boards_total)} of {view.boards_total}: {view.cards_done} cards and {view.files_done} files so far.
        </p>
      )}
      {view.status === "done" && (
        <p>
          Import finished: {view.cards_done} cards and {view.files_done} files.
        </p>
      )}
      {view.status === "done_with_errors" && (
        <p className="form-error" role="alert">
          Import finished with errors ({view.error}) {view.cards_done} cards and {view.files_done} files were imported.
        </p>
      )}
      {(view.status === "failed" || view.status === "cancelled") && (
        <p className="form-error" role="alert">
          {view.status === "cancelled" ? "The import was cancelled." : `The import failed: ${view.error}`} {view.cards_done} cards and {view.files_done} files were imported before.
        </p>
      )}
      <progress aria-label="Import progress" max={view.boards_total} value={view.boards_done} />
      <ul className="trello-results">
        {view.boards.map((board, index) => (
          <li key={board.trello_id} className={`trello-result is-${board.state}`}>
            <span className="trello-result-name">
              {board.state === "done" && board.board_id ? <Link to={`/b/${board.board_id}`}>{board.name}</Link> : board.name || `Board ${index + 1}`}
              {teamName(board.team_id) && <span className="hint"> in {teamName(board.team_id)}</span>}
            </span>
            <span className="trello-result-state">{stateText(board)}</span>
            {board.error && <p className="form-error">{board.error}</p>}
            {board.warnings.length > 0 && (
              <details>
                <summary>{board.warnings.length === 1 ? "1 note" : `${board.warnings.length} notes`}</summary>
                <ul className="import-warnings">
                  {board.warnings.map((warning) => (
                    <li key={warning}>{warning}</li>
                  ))}
                </ul>
              </details>
            )}
          </li>
        ))}
      </ul>
      {isActive ? (
        <button className="button" onClick={onCancel} disabled={isBusy}>
          {view.status === "queued" ? "Cancel" : "Cancel after the current board"}
        </button>
      ) : (
        <button className="button" onClick={onDismiss}>
          Import more boards
        </button>
      )}
    </div>
  );
}
