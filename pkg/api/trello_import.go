package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/storage"
	"github.com/gentoomaniac/lanes/pkg/trello"
	"github.com/gentoomaniac/lanes/pkg/trelloimport"
)

// Limits of the account import. They protect the instance, not just one user: every import reads
// from Trello, fills the database and the file store.
const (
	// maxRunningTrelloImports is how many imports run at once on one server; more wait in the
	// queue, first in first out.
	maxRunningTrelloImports = 2
	// maxQueuedTrelloImports is how many imports may wait on one server; beyond it starting one
	// answers 503.
	maxQueuedTrelloImports = 100
	// trelloImportsPerUserPerHour limits how often one user can start an import.
	trelloImportsPerUserPerHour = 5
	// trelloImportDeadline ends an import that takes longer; the token lasts an hour anyway.
	trelloImportDeadline = 2 * time.Hour

	// importFinishTimeout bounds recording the end of an import, which runs even when the
	// server is stopping.
	importFinishTimeout = 5 * time.Second
)

const (
	// defaultDownloadBytesPerImport bounds everything one import reads from Trello's file
	// downloads, failed and partial downloads included.
	defaultDownloadBytesPerImport int64 = 2 << 30
	// defaultDownloadBytesPerDay bounds the same for all imports of the instance started within 24
	// hours. Files beyond a budget stay links.
	defaultDownloadBytesPerDay int64 = 20 << 30
)

var errTooManyTrelloImports = newError(http.StatusTooManyRequests, "too many imports started, try again later")

// trelloIDPattern is the form of Trello's object ids.
var trelloIDPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

// Statuses of an import, and states of a board in it.
const (
	importQueued          = "queued"
	importRunning         = "running"
	importDone            = "done"
	importDoneWithErrors  = "done_with_errors"
	importFailed          = "failed"
	importCancelled       = "cancelled"
	boardPending          = "pending"
	boardRunning          = "running"
	boardDone             = "done"
	boardFailed           = "failed"
	maxBoardNameRunes     = 200
	connectionEndedReason = "The Trello connection ended (disconnected or expired) before all boards were imported."
)

var (
	errImportCancelled = errors.New("the import was cancelled")
	// errImporterDeactivated stops an import whose account was deactivated.
	errImporterDeactivated = newError(http.StatusForbidden, "this account is deactivated")
	// errImportDeadline marks the end of an import that ran out of time.
	errImportDeadline = errors.New("the import took too long")
)

func (s *Server) registerTrelloImportJobRoutes() {
	s.routeAuthed("POST /api/import/trello/imports", peopleOnly(s.startTrelloImport))
	s.routeAuthed("GET /api/import/trello/imports/latest", peopleOnly(s.getLatestTrelloImport))
	s.routeAuthed("GET /api/import/trello/imports/{id}", peopleOnly(s.getTrelloImport))
	s.routeAuthed("POST /api/import/trello/imports/{id}/cancel", peopleOnly(s.cancelTrelloImport))
}

// importBoardState is the progress and result of one chosen board; the list of them is the
// boards column of trello_imports.
type importBoardState struct {
	TrelloID string  `json:"trello_id"`
	TeamID   *string `json:"team_id"`
	Name     string  `json:"name"`
	State    string  `json:"state"`
	// BoardID is the new Lanes board once the state is done.
	BoardID  *string  `json:"board_id"`
	Cards    int      `json:"cards"`
	Files    int      `json:"files"`
	Warnings []string `json:"warnings"`
	Error    string   `json:"error,omitempty"`
}

// trelloImportView is what the progress page shows.
type trelloImportView struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// QueuePosition is 1 for the import that starts next; only set while queued.
	QueuePosition int                `json:"queue_position,omitempty"`
	Error         string             `json:"error,omitempty"`
	StartedAt     time.Time          `json:"started_at"`
	FinishedAt    *time.Time         `json:"finished_at"`
	CardsDone     int                `json:"cards_done"`
	FilesDone     int                `json:"files_done"`
	BoardsTotal   int                `json:"boards_total"`
	BoardsDone    int                `json:"boards_done"`
	Boards        []importBoardState `json:"boards"`
}

func (s *Server) loadTrelloImport(ctx context.Context, userID, importID string) (trelloImportView, error) {
	query := `SELECT id, status, error, started_at, finished_at, cards_done, files_done, boards,
	                 CASE WHEN status = 'queued' THEN (SELECT count(*) FROM trello_imports q WHERE q.status = 'queued' AND q.started_at <= trello_imports.started_at) ELSE 0 END
	          FROM trello_imports WHERE user_id = $1`
	args := []any{userID}
	if importID != "" {
		query += ` AND id = $2`
		args = append(args, importID)
	}
	var view trelloImportView
	var rawBoards []byte
	err := s.db.QueryRow(ctx, query+` ORDER BY started_at DESC LIMIT 1`, args...).
		Scan(&view.ID, &view.Status, &view.Error, &view.StartedAt, &view.FinishedAt, &view.CardsDone, &view.FilesDone, &rawBoards, &view.QueuePosition)
	if err != nil {
		return view, err
	}
	if err := json.Unmarshal(rawBoards, &view.Boards); err != nil {
		return view, err
	}
	view.BoardsTotal = len(view.Boards)
	for _, board := range view.Boards {
		if board.State == boardDone || board.State == boardFailed {
			view.BoardsDone++
		}
	}
	return view, nil
}

func (s *Server) getTrelloImport(w http.ResponseWriter, r *http.Request, me *user) error {
	importID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	view, err := s.loadTrelloImport(r.Context(), me.ID, importID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, view)
	return nil
}

// getLatestTrelloImport lets the page find its import again after a reload. The answer is null
// for somebody who never imported, which is no error.
func (s *Server) getLatestTrelloImport(w http.ResponseWriter, r *http.Request, me *user) error {
	view, err := s.loadTrelloImport(r.Context(), me.ID, "")
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusOK, nil)
		return nil
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, view)
	return nil
}

// cancelTrelloImport stops a waiting import at once and a running one after the board it is on.
func (s *Server) cancelTrelloImport(w http.ResponseWriter, r *http.Request, me *user) error {
	importID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// A waiting import never runs, so nobody else drops its token; that happens in the same
	// transaction as the status change, before a new import or connection can start.
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(r.Context(),
			cancelTrelloImportsSQL+` AND id = $2 RETURNING status`, me.ID, importID).Scan(&status)
		if err != nil || status != importCancelled {
			return err
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM trello_connections WHERE user_id = $1`, me.ID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.loadTrelloImport(r.Context(), me.ID, importID); err != nil {
			return err
		}
		return newError(http.StatusConflict, "the import is over already")
	}
	if err != nil {
		return err
	}
	view, err := s.loadTrelloImport(r.Context(), me.ID, importID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, view)
	return nil
}

type startTrelloImportRequest struct {
	Boards []struct {
		TrelloID string `json:"trello_id"`
		// Name is only shown on the progress page until the board is read from Trello.
		Name string `json:"name"`
		// TeamID is the team to create the board in; null creates a personal board.
		TeamID *string `json:"team_id" doc:"The team to create the board in; null for a personal board."`
	} `json:"boards"`
	Mapping map[string]*string `json:"mapping" doc:"Trello member id to Lanes user id; null leaves a member unmapped."`
}

// startTrelloImport records the import and queues it for a worker. Who may create boards in
// which team is checked again for every board when it is written.
func (s *Server) startTrelloImport(w http.ResponseWriter, r *http.Request, me *user) error {
	var body startTrelloImportRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if len(body.Boards) == 0 || len(body.Boards) > maxBoardsPerImport {
		return badRequest(fmt.Sprintf("choose between 1 and %d boards", maxBoardsPerImport))
	}
	mapping, _, err := parseTrelloMapping(trelloImportOptions{Mapping: body.Mapping})
	if err != nil {
		return err
	}
	states := make([]importBoardState, len(body.Boards))
	for i, board := range body.Boards {
		if !trelloIDPattern.MatchString(board.TrelloID) || slices.ContainsFunc(states[:i], func(s importBoardState) bool { return s.TrelloID == board.TrelloID }) {
			return badRequest("a board id is not valid or appears twice")
		}
		if board.TeamID != nil {
			teamID, err := parseID(*board.TeamID)
			if err != nil {
				return err
			}
			board.TeamID = &teamID
		}
		states[i] = importBoardState{TrelloID: board.TrelloID, Name: clipText(board.Name, maxBoardNameRunes), TeamID: board.TeamID, State: boardPending, Warnings: []string{}}
	}
	if _, err := s.trelloClientFor(r.Context(), s.db, me.ID); err != nil {
		return err
	}
	if !s.trelloStartLimit.allow(me.ID, 1) {
		return errTooManyTrelloImports
	}
	rawBoards, err := json.Marshal(states)
	if err != nil {
		return err
	}
	var importID string
	// In a transaction that checks the token again; the job is queued only once it committed.
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `INSERT INTO trello_imports (user_id, status, boards) VALUES ($1, 'queued', $2) RETURNING id`,
			me.ID, rawBoards).Scan(&importID)
	})
	if isUniqueViolation(err) {
		return newError(http.StatusConflict, "an import of yours is still waiting or running")
	}
	if err != nil {
		return err
	}

	job := &trelloImportJob{s: s, id: importID, userID: me.ID, mapping: mapping, boards: states}
	select {
	case s.trelloQueue <- job:
	default:
		s.failTrelloImport(r.Context(), importID, "The server has too many imports waiting.")
		return newError(http.StatusServiceUnavailable, "busy, try again later")
	}
	view, err := s.loadTrelloImport(r.Context(), me.ID, importID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, view)
	return nil
}

// requireActiveImporter runs in every transaction that writes an imported board, after the
// importer's row was locked (importPlan): the deactivation locks it exclusively, so an
// import cannot write as an account that was deactivated while the import waited or ran.
func requireActiveImporter(ctx context.Context, tx pgx.Tx, importerID string) error {
	isDeactivated, err := userIsDeactivated(ctx, tx, importerID)
	if err != nil {
		return err
	}
	if isDeactivated {
		return errImporterDeactivated
	}
	return nil
}

// cancelTrelloImportsSQL cancels the queued and running imports of the user in $1: a queued one
// is over at once, a running one stops at its next step. Add conditions and RETURNING to it.
const cancelTrelloImportsSQL = `UPDATE trello_imports SET cancel_requested = true,
	        status = CASE WHEN status = 'queued' THEN 'cancelled' ELSE status END,
	        finished_at = CASE WHEN status = 'queued' THEN now() ELSE finished_at END
	 WHERE user_id = $1 AND status IN ('queued', 'running')`

// stopTrelloImportsOf ends the Trello imports of a user who was deactivated: queued ones never
// run, running ones stop at their next step, and the stored Trello token goes, so that nothing
// can be read for the account any more.
func stopTrelloImportsOf(ctx context.Context, tx pgx.Tx, userID string) error {
	_, err := tx.Exec(ctx, cancelTrelloImportsSQL, userID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM trello_connections WHERE user_id = $1`, userID)
	return err
}

// failTrelloImport ends an import that is queued or running, deletes the staged files and the
// token like a normal end would, and says whether it did.
func (s *Server) failTrelloImport(ctx context.Context, importID, reason string) bool {
	var staged []string
	var isFailed bool
	// The token goes in the transaction that frees the user's slot: a new import or connection
	// started right after cannot lose its token to this cleanup. inTx may run the function again
	// after a deadlock: what it found is taken from the last run only, so files the first run
	// saw are never deleted on account of a run that was rolled back.
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		staged, isFailed, err = failTrelloImportIn(ctx, tx, importID, reason)
		return err
	})
	if err != nil {
		log.Error().Err(err).Str("import", importID).Msg("fail a Trello import")
		return false
	}
	s.removeFiles(ctx, staged)
	return isFailed
}

// failTrelloImportIn fails the import in the transaction and returns its staged file keys, which
// the caller deletes once the transaction has committed; none, and false, when the import was not
// queued or running.
func failTrelloImportIn(ctx context.Context, tx pgx.Tx, importID, reason string) (staged []string, isFailed bool, err error) {
	var userID string
	err = tx.QueryRow(ctx,
		`WITH old AS (SELECT staged_keys FROM trello_imports WHERE id = $1 FOR UPDATE)
		 UPDATE trello_imports t SET status = 'failed', error = $2, finished_at = now(), staged_keys = '{}'
		 FROM old
		 WHERE t.id = $1 AND t.status IN ('queued', 'running')
		 RETURNING t.user_id, old.staged_keys`, importID, reason).Scan(&userID, &staged)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM trello_connections WHERE user_id = $1`, userID)
	return staged, err == nil, err
}

// releaseStagedFiles deletes the files that no board took over, whatever way the job ended.
func (s *Server) releaseStagedFiles(ctx context.Context, importID string) {
	var staged []string
	err := s.db.QueryRow(ctx,
		`WITH old AS (SELECT staged_keys FROM trello_imports WHERE id = $1 FOR UPDATE)
		 UPDATE trello_imports t SET staged_keys = '{}' FROM old WHERE t.id = $1 RETURNING old.staged_keys`, importID).Scan(&staged)
	if err != nil {
		log.Error().Err(err).Str("import", importID).Msg("release staged Trello files")
		return
	}
	s.removeFiles(ctx, staged)
}

// startTrelloImportWorkers fails the imports that the last run of the server left behind and
// runs the workers that take imports from the queue.
func (s *Server) startTrelloImportWorkers(ctx context.Context) {
	s.failInterruptedTrelloImports(ctx)
	for range maxRunningTrelloImports {
		s.workers.start("Trello import", func() {
			for {
				select {
				case job := <-s.trelloQueue:
					job.run(ctx)
				case <-ctx.Done():
					return
				}
			}
		})
	}
}

// failInterruptedTrelloImports fails the imports that are still queued or running when the
// server starts. There is one server process, and the queue lives in its memory, so a restart
// ended them; nothing resumes them.
func (s *Server) failInterruptedTrelloImports(ctx context.Context) {
	rows, err := s.db.Query(ctx, `SELECT id FROM trello_imports WHERE status IN ('queued', 'running')`)
	if err != nil {
		log.Error().Err(err).Msg("look for interrupted Trello imports")
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		log.Error().Err(err).Msg("look for interrupted Trello imports")
		return
	}
	for _, importID := range ids {
		s.failTrelloImport(ctx, importID, "The import was interrupted by a server restart. Start it again.")
	}
}

// trelloImportJob imports the chosen boards one after the other, each in its own transaction,
// and keeps its progress in the trello_imports row. Only the worker running it touches its
// fields. It reads the Trello token from the database whenever it talks to Trello, so a
// disconnect or the expiry of the token stops it.
type trelloImportJob struct {
	s      *Server
	id     string
	userID string
	// mapping is one Trello member to Lanes user mapping for all boards.
	mapping         map[string]string
	boards          []importBoardState
	cardsDone       int
	filesDone       int
	bytesDownloaded int64
}

func (j *trelloImportJob) run(serverCtx context.Context) {
	tag, err := j.s.db.Exec(serverCtx, `UPDATE trello_imports SET status = 'running' WHERE id = $1 AND status = 'queued'`, j.id)
	if err != nil || tag.RowsAffected() == 0 {
		return // cancelled while it waited, or the server is stopping
	}
	ctx, cancel := context.WithTimeoutCause(serverCtx, trelloImportDeadline, errImportDeadline)
	defer cancel()
	if _, err := j.client(ctx); errors.Is(err, errTrelloNotConnected) {
		j.finish(context.WithoutCancel(serverCtx), importFailed, "The Trello connection expired while the import was waiting: connect again.")
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error().Any("panic", recovered).Msg("Trello import crashed")
			j.finish(context.WithoutCancel(serverCtx), importFailed, "The import stopped unexpectedly.")
		}
	}()

	for i := range j.boards {
		if err := j.stopReason(ctx); err != nil {
			j.finishStopped(context.WithoutCancel(serverCtx), err)
			return
		}
		if err := j.importBoard(ctx, &j.boards[i]); err != nil {
			j.finishStopped(context.WithoutCancel(serverCtx), err)
			return
		}
	}

	// The deadline may have passed during the last board; the end is recorded anyway.
	endCtx := context.WithoutCancel(serverCtx)
	failed := 0
	for _, board := range j.boards {
		if board.State == boardFailed {
			failed++
		}
	}
	switch {
	case failed == 0:
		j.finish(endCtx, importDone, "")
	case failed == len(j.boards):
		j.finish(endCtx, importFailed, "None of the boards could be imported.")
	default:
		j.finish(endCtx, importDoneWithErrors, fmt.Sprintf("%d of %d boards could not be imported.", failed, len(j.boards)))
	}
}

// stopReason says why the job has to stop before the next step, or nil. It looks at the
// database: the person may have cancelled or disconnected, or the token expired.
func (j *trelloImportJob) stopReason(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	var isCancelRequested bool
	if err := j.s.db.QueryRow(ctx, `SELECT cancel_requested FROM trello_imports WHERE id = $1`, j.id).Scan(&isCancelRequested); err != nil {
		return err
	}
	if isCancelRequested {
		return errImportCancelled
	}
	return nil
}

// client returns a client with the token as it is now, or errTrelloNotConnected.
func (j *trelloImportJob) client(ctx context.Context) (*trello.Client, error) {
	return j.s.trelloClientFor(ctx, j.s.db, j.userID)
}

// finishStopped ends the job for a reason that is not a normal end.
func (j *trelloImportJob) finishStopped(ctx context.Context, reason error) {
	for i := range j.boards {
		if j.boards[i].State == boardRunning {
			j.boards[i].State, j.boards[i].Error = boardFailed, "The import stopped before this board was finished."
		}
	}
	switch {
	case errors.Is(reason, errImportCancelled):
		j.finish(ctx, importCancelled, "")
	case errors.Is(reason, errTrelloNotConnected):
		j.finish(ctx, importFailed, connectionEndedReason)
	case errors.Is(reason, errImporterDeactivated):
		j.finish(ctx, importFailed, "The account was deactivated during the import.")
	case errors.Is(reason, errImportDeadline):
		j.finish(ctx, importFailed, "The import took too long and was stopped.")
	case errors.Is(reason, context.Canceled):
		j.finish(ctx, importFailed, "The server stopped during the import.")
	default:
		log.Error().Err(reason).Str("import", j.id).Msg("stop the Trello import")
		j.finish(ctx, importFailed, "The import stopped unexpectedly.")
	}
}

// save writes the progress; the page polls it.
func (j *trelloImportJob) save(ctx context.Context) {
	rawBoards, err := json.Marshal(j.boards)
	if err == nil {
		_, err = j.s.db.Exec(ctx, `UPDATE trello_imports SET boards = $2, cards_done = $3, files_done = $4, bytes_downloaded = $5 WHERE id = $1`,
			j.id, rawBoards, j.cardsDone, j.filesDone, j.bytesDownloaded)
	}
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Str("import", j.id).Msg("save Trello import progress")
	}
}

// finish ends the import and drops the stored token: it has served its purpose.
func (j *trelloImportJob) finish(ctx context.Context, status, message string) {
	// ctx has often outlived the server's context, so it needs a deadline of its own.
	ctx, cancel := context.WithTimeout(ctx, importFinishTimeout)
	defer cancel()
	j.s.metrics.jobRan("Trello import", status)
	j.save(ctx)
	_, err := j.s.db.Exec(ctx,
		`WITH ended AS (UPDATE trello_imports SET status = $2, error = $3, finished_at = now() WHERE id = $1)
		 DELETE FROM trello_connections WHERE user_id = $4`, j.id, status, message, j.userID)
	if err != nil {
		log.Error().Err(err).Str("import", j.id).Msg("finish Trello import")
	}
	j.s.releaseStagedFiles(ctx, j.id) // a crash or a stop mid-board may have left some
}

// importBoard imports one board. A board that fails is recorded and the import goes on; the
// returned error is only for reasons to stop the whole import.
func (j *trelloImportJob) importBoard(ctx context.Context, board *importBoardState) error {
	board.State = boardRunning
	j.save(ctx)

	fail := func(message string, err error) error {
		log.Error().Err(err).Str("import", j.id).Str("trello_board", board.TrelloID).Msg(message)
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			message = apiErr.message
		}
		board.State, board.Error = boardFailed, message
		j.save(ctx)
		return nil
	}

	client, err := j.client(ctx)
	if err != nil {
		return err
	}
	export, err := client.Export(ctx, board.TrelloID)
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if err != nil {
		return fail("Could not read the board from Trello.", err)
	}
	board.Name, board.Cards = clipText(export.Name, maxBoardNameRunes), len(export.Cards)
	j.save(ctx)

	files, fileWarnings, err := j.downloadFiles(ctx, export, board)
	if err != nil {
		j.dropStaged(context.WithoutCancel(ctx), files)
		return err
	}
	var plan *trelloimport.Plan
	err = j.s.inTxPlanned(ctx, importPlan(j.userID, slices.Collect(maps.Values(j.mapping)), board.TeamID), func(tx pgx.Tx) error {
		if err := requireActiveImporter(ctx, tx, j.userID); err != nil {
			return err
		}
		mapping, leftOut, err := restrictMapping(ctx, tx, j.userID, board.TeamID, j.mapping)
		if err != nil {
			return err
		}
		plan = trelloimport.BuildPlanWithFiles(export, mapping, j.userID, files)
		if leftOut > 0 {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%d mapped people are not added to this board: they are not members of its team.", leftOut))
		}
		if err := trelloimport.Import(ctx, tx, plan, j.s.importTarget(j.userID, board.TeamID, visibilityMembers, plan.Title)); err != nil {
			return err
		}
		if err := unstageFiles(ctx, tx, j.id, files); err != nil { // the board owns the files now
			return err
		}
		if err := emitOverviewHints(ctx, tx, eventOverviewChanged, importedBoardAudience(j.userID, board.TeamID, plan.BoardMemberIDs)); err != nil {
			return err
		}
		if board.TeamID != nil || len(plan.BoardMemberIDs) > 0 {
			return sendChatEvent(ctx, tx, "", chatEvent{Type: eventChannelsChanged})
		}
		return sendChatEvent(ctx, tx, "", chatEvent{Type: eventChannelsChanged, UserID: j.userID})
	})
	if err != nil {
		j.dropStaged(context.WithoutCancel(ctx), files)
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		if errors.Is(err, errImporterDeactivated) {
			return err // no board of this import is written any more
		}
		return fail("Could not write the board.", err)
	}

	board.State, board.BoardID, board.Name = boardDone, &plan.BoardID, plan.Title
	board.Warnings = append(append([]string{}, plan.Warnings...), fileWarnings...)
	j.cardsDone += board.Cards
	j.save(ctx)
	return nil
}

// unstageFiles removes the keys of files from the job's staged list: they belong to a board now.
func unstageFiles(ctx context.Context, tx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, importID string, files map[string]trelloimport.StoredFile,
) error {
	keys := fileKeys(files)
	_, err := tx.Exec(ctx, `UPDATE trello_imports SET staged_keys = ARRAY(SELECT k FROM unnest(staged_keys) k WHERE k <> ALL($2::text[])) WHERE id = $1`, importID, keys)
	return err
}

func fileKeys(files map[string]trelloimport.StoredFile) []string {
	keys := make([]string, 0, len(files))
	for _, file := range files {
		keys = append(keys, file.StorageKey)
	}
	return keys
}

// dropStaged deletes files that were stored for a board that did not get written.
func (j *trelloImportJob) dropStaged(ctx context.Context, files map[string]trelloimport.StoredFile) {
	if len(files) == 0 {
		return
	}
	j.s.removeFiles(ctx, fileKeys(files))
	if err := unstageFiles(ctx, j.s.db, j.id, files); err != nil {
		log.Error().Err(err).Str("import", j.id).Msg("forget staged Trello files")
	}
}

// restrictMapping returns the part of the mapping that can be applied to a board of the given
// team (nil: personal) and how many mapped users were left out. It runs in the import
// transaction: for a team the team row is share-locked by importPlan, like in the file import, and it requires the
// importer to be a member. Users who do not exist (any more), or are not in the team, are left
// out instead of failing the board.
func restrictMapping(ctx context.Context, tx pgx.Tx, importerID string, teamID *string, mapping map[string]string) (map[string]string, int, error) {
	userIDs := make([]string, 0, len(mapping))
	for _, userID := range mapping {
		if !slices.Contains(userIDs, userID) {
			userIDs = append(userIDs, userID)
		}
	}
	query := `SELECT id FROM users WHERE id = ANY($1::uuid[]) AND NOT is_bot`
	args := []any{userIDs}
	if teamID != nil {
		var isMember bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)`, *teamID, importerID).Scan(&isMember); err != nil {
			return nil, 0, err
		}
		if !isMember {
			return nil, 0, newError(http.StatusNotFound, "you are not a member of the team")
		}
		query = `SELECT tm.user_id FROM team_members tm JOIN users u ON u.id = tm.user_id
		 WHERE tm.team_id = $2 AND tm.user_id = ANY($1::uuid[]) AND NOT u.is_bot`
		args = append(args, *teamID)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	allowed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, 0, err
	}
	restricted := make(map[string]string, len(mapping))
	for trelloID, userID := range mapping {
		if slices.Contains(allowed, userID) {
			restricted[trelloID] = userID
		}
	}
	return restricted, len(userIDs) - len(allowed), nil
}

// reserveDailyBytes takes bytes from the instance's budget of the day before they are read, in
// one statement, so imports running at the same time cannot overspend it together. It returns
// the day it took them from, for refunding what is not used.
func (j *trelloImportJob) reserveDailyBytes(ctx context.Context, bytes int64) (day time.Time, isReserved bool, err error) {
	err = j.s.db.QueryRow(ctx,
		`INSERT INTO trello_download_budget (day, used) SELECT (now() AT TIME ZONE 'utc')::date, $1::bigint WHERE $1::bigint <= $2::bigint
		 ON CONFLICT (day) DO UPDATE SET used = trello_download_budget.used + $1 WHERE trello_download_budget.used + $1 <= $2
		 RETURNING day`, bytes, j.s.downloadBytesPerDay).Scan(&day)
	if errors.Is(err, pgx.ErrNoRows) {
		return day, false, nil
	}
	return day, err == nil, err
}

// refundDailyBytes gives back what a download reserved but did not read. A download reads at
// most what it reserved, so the amount is never negative.
func (j *trelloImportJob) refundDailyBytes(ctx context.Context, day time.Time, bytes int64) {
	if bytes <= 0 {
		return
	}
	if _, err := j.s.db.Exec(ctx, `UPDATE trello_download_budget SET used = greatest(0, used - $2) WHERE day = $1`, day, bytes); err != nil {
		log.Error().Err(err).Str("import", j.id).Msg("refund Trello download budget")
	}
}

// budgetedDownload is the outcome of downloadWithinBudget.
type budgetedDownload struct {
	file trelloimport.StoredFile
	// isBudgetSpent is set when the daily budget could not take the download; nothing was fetched.
	isBudgetSpent bool
	// err is the failure of the download itself, for the caller to turn into a warning.
	err error
}

// downloadWithinBudget runs download under a reservation of the daily download budget for up to
// allowance bytes, refunds what the download did not use and saves the import's progress. The
// error it returns ends the import: the budget could not be read, Trello is not connected any
// more or the import was cancelled.
func (j *trelloImportJob) downloadWithinBudget(ctx context.Context, allowance int64, download func() (trelloimport.StoredFile, error)) (budgetedDownload, error) {
	// One byte more than the file may have is read to tell that it is too large, so that byte
	// is reserved too.
	reserved := allowance + 1
	day, isReserved, err := j.reserveDailyBytes(ctx, reserved)
	if err != nil {
		return budgetedDownload{}, err
	}
	if !isReserved {
		return budgetedDownload{isBudgetSpent: true}, nil
	}
	bytesBefore := j.bytesDownloaded
	file, err := download()
	j.refundDailyBytes(context.WithoutCancel(ctx), day, reserved-(j.bytesDownloaded-bytesBefore))
	j.save(ctx) // the bytes count even when the download failed
	if errors.Is(err, errTrelloNotConnected) || context.Cause(ctx) != nil {
		return budgetedDownload{}, cmp.Or(err, context.Cause(ctx))
	}
	return budgetedDownload{file: file, err: err}, nil
}

// downloadFiles fetches the files attached to the cards that will be imported and stores them.
// A file is left as a link when it is over the upload limit or what is left of the budgets, or
// when its download fails; the warnings say how many. Trello's announced size is only a first
// check: the download is cut at the allowance while reading, and every byte read counts.
// The error is for reasons to stop the whole import; the files stored so far are returned with it.
func (j *trelloImportJob) downloadFiles(ctx context.Context, export *trelloimport.Export, board *importBoardState) (map[string]trelloimport.StoredFile, []string, error) {
	files := map[string]trelloimport.StoredFile{}
	maxFileBytes, err := j.s.maxUploadBytes(ctx, j.s.db)
	if err != nil {
		return files, []string{"Attachment files could not be downloaded."}, nil
	}
	var warnings []string
	photo, backgroundWarning, err := j.downloadBackground(ctx, export, maxFileBytes)
	if err != nil {
		return files, nil, err
	}
	if photo != nil {
		files[trelloimport.BackgroundFileKey] = *photo
	}
	if backgroundWarning != "" {
		warnings = append(warnings, backgroundWarning)
	}
	listIDs := make(map[string]bool, len(export.Lists))
	for _, list := range export.Lists {
		listIDs[list.ID] = true
	}
	var tooLarge, failed int
	for _, card := range export.Cards {
		if !listIDs[card.IDList] {
			continue
		}
		for _, attachment := range card.Attachments {
			if !attachment.IsUpload || attachment.ID == "" {
				continue
			}
			if cause := context.Cause(ctx); cause != nil {
				return files, nil, cause
			}
			// The file may take what Trello announces for it (what it may take at most, when Trello
			// does not say); reading stops there, so a file that lies about its size is cut.
			allowance := min(maxFileBytes, j.s.downloadBytesPerImport-j.bytesDownloaded)
			if attachment.Bytes > allowance {
				tooLarge++
				continue
			}
			if attachment.Bytes > 0 {
				allowance = attachment.Bytes
			}
			if allowance <= 0 {
				tooLarge++
				continue
			}
			download, err := j.downloadWithinBudget(ctx, allowance, func() (trelloimport.StoredFile, error) {
				return j.downloadFile(ctx, card.ID, attachment, allowance)
			})
			if err != nil {
				return files, nil, err
			}
			switch {
			case download.isBudgetSpent || errors.Is(download.err, trello.ErrTooLarge) || errors.Is(download.err, storage.ErrTooLarge):
				tooLarge++
			case download.err != nil:
				log.Warn().Err(download.err).Str("import", j.id).Msg("download a Trello attachment")
				failed++
			default:
				files[attachment.ID] = download.file
				j.filesDone++
				board.Files++
				j.save(ctx)
			}
		}
	}
	if tooLarge > 0 {
		warnings = append(warnings, fmt.Sprintf("%d files are larger than the upload limit (%s) or than what this import or the server may still download, and stay links in the card descriptions.", tooLarge, formatMB(maxFileBytes)))
	}
	if failed > 0 {
		warnings = append(warnings, fmt.Sprintf("%d files could not be downloaded and stay links in the card descriptions.", failed))
	}
	return files, warnings, nil
}

// countingReader adds the bytes read to a counter.
type countingReader struct {
	reader io.Reader
	count  *int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	*c.count += int64(n)
	return n, err
}

// downloadFile stores one attachment, reading at most maxBytes. Like for uploads, the type comes
// from the file's first bytes: neither Trello's claim nor the name is trusted. The key of the
// stored file is recorded on the job row until the board that owns it is written.
func (j *trelloImportJob) downloadFile(ctx context.Context, cardID string, attachment trelloimport.Attachment, maxBytes int64) (trelloimport.StoredFile, error) {
	client, err := j.client(ctx)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	body, err := client.Download(ctx, cardID, attachment.ID, attachment.Name, maxBytes)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	defer body.Close()
	return j.stageDownload(ctx, body, cleanFilename(attachment.Name), maxBytes, nil)
}

// stageDownload stores a downloaded body (see storeDownload) and records its key on the job row.
func (j *trelloImportJob) stageDownload(ctx context.Context, body io.Reader, name string, maxBytes int64, isAccepted func(contentType string) bool) (trelloimport.StoredFile, error) {
	file, err := j.s.storeDownload(ctx, body, name, maxBytes, &j.bytesDownloaded, isAccepted)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	_, err = j.s.db.Exec(ctx, `UPDATE trello_imports SET staged_keys = array_append(staged_keys, $2) WHERE id = $1`, j.id, file.StorageKey)
	if err != nil {
		j.s.removeFiles(context.WithoutCancel(ctx), []string{file.StorageKey})
		return trelloimport.StoredFile{}, err
	}
	return file, nil
}

// storeDownload stores a downloaded body of at most maxBytes, adding the bytes read to bytesRead.
// The type comes from the first bytes; with isAccepted, other types are refused (errNotAPhoto)
// before anything is stored.
func (s *Server) storeDownload(ctx context.Context, body io.Reader, name string, maxBytes int64, bytesRead *int64, isAccepted func(contentType string) bool) (trelloimport.StoredFile, error) {
	// One byte more than allowed tells the file store that the file is too large; nothing beyond
	// is read.
	counted := countingReader{reader: io.LimitReader(body, maxBytes+1), count: bytesRead}
	head := make([]byte, sniffLength)
	n, err := io.ReadFull(counted, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return trelloimport.StoredFile{}, err
	}
	head = head[:n]
	contentType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	if isAccepted != nil && !isAccepted(contentType) {
		return trelloimport.StoredFile{}, errNotAPhoto
	}
	stored, err := s.store.Put(ctx, io.MultiReader(bytes.NewReader(head), counted), maxBytes, contentType)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	return trelloimport.StoredFile{Name: name, ContentType: contentType, StorageKey: stored.Key, Size: stored.Size}, nil
}

// errNotAPhoto means a background photo is not a JPEG, PNG or WebP image.
var errNotAPhoto = errors.New("the background is not a JPEG, PNG or WebP image")

func isPhotoType(contentType string) bool {
	return contentType == "image/jpeg" || contentType == "image/png" || contentType == "image/webp"
}

// photoWarning is the import warning for a board whose photo background became a gradient. It
// names the board only: addresses of photos carry query strings that do not belong in warnings.
func photoWarning(boardName string) string {
	return fmt.Sprintf("Board %q: the photo background could not be copied; it is replaced by a gradient.", clipText(boardName, maxBoardNameRunes))
}

// downloadBackground fetches the board's photo background into the file store, within the same
// byte budgets as the attachment files. Without a photo it returns nothing; a photo that could not
// be copied comes back as a warning.
func (j *trelloImportJob) downloadBackground(ctx context.Context, export *trelloimport.Export, maxFileBytes int64) (photo *trelloimport.StoredFile, warning string, err error) {
	photoURL := export.BackgroundPhotoURL()
	if photoURL == "" {
		return nil, "", nil
	}
	allowance := min(maxFileBytes, j.s.downloadBytesPerImport-j.bytesDownloaded)
	if allowance <= 0 {
		return nil, photoWarning(export.Name), nil
	}
	download, err := j.downloadWithinBudget(ctx, allowance, func() (trelloimport.StoredFile, error) {
		return j.downloadPhoto(ctx, photoURL, allowance)
	})
	switch {
	case err != nil:
		return nil, "", err
	case download.isBudgetSpent:
		return nil, photoWarning(export.Name), nil
	case download.err != nil:
		log.Warn().Err(download.err).Str("import", j.id).Msg("download a Trello background photo")
		return nil, photoWarning(export.Name), nil
	}
	return &download.file, "", nil
}

func (j *trelloImportJob) downloadPhoto(ctx context.Context, photoURL string, maxBytes int64) (trelloimport.StoredFile, error) {
	client, err := j.client(ctx)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	body, err := client.DownloadPhoto(ctx, photoURL, maxBytes)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	defer body.Close()
	return j.stageDownload(ctx, body, "background", maxBytes, isPhotoType)
}

// clipText cuts text to at most maxRunes characters.
func clipText(text string, maxRunes int) string {
	runes := []rune(text)
	return string(runes[:min(len(runes), maxRunes)])
}
