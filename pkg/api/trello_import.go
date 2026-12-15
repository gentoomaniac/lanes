package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// maxDownloadBytesPerImport bounds all attachment files one account import downloads; files
// beyond it stay links.
const maxDownloadBytesPerImport = 2 << 30

// trelloIDPattern is the form of Trello's object ids.
var trelloIDPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

// States of a board in an import.
const (
	boardPending = "pending"
	boardRunning = "running"
	boardDone    = "done"
	boardFailed  = "failed"
)

func (s *Server) registerTrelloImportJobRoutes() {
	s.routeAuthed("POST /api/import/trello/imports", s.startTrelloImport)
	s.routeAuthed("GET /api/import/trello/imports/latest", s.getLatestTrelloImport)
	s.routeAuthed("GET /api/import/trello/imports/{id}", s.getTrelloImport)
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
	ID          string             `json:"id"`
	Status      string             `json:"status"`
	Error       string             `json:"error,omitempty"`
	StartedAt   time.Time          `json:"started_at"`
	FinishedAt  *time.Time         `json:"finished_at"`
	CardsDone   int                `json:"cards_done"`
	FilesDone   int                `json:"files_done"`
	BoardsTotal int                `json:"boards_total"`
	BoardsDone  int                `json:"boards_done"`
	Boards      []importBoardState `json:"boards"`
}

func (s *Server) loadTrelloImport(ctx context.Context, userID, importID string) (trelloImportView, error) {
	query := `SELECT id, status, error, started_at, finished_at, cards_done, files_done, boards FROM trello_imports WHERE user_id = $1`
	args := []any{userID}
	if importID != "" {
		query += ` AND id = $2`
		args = append(args, importID)
	}
	var view trelloImportView
	var rawBoards []byte
	err := s.db.QueryRow(ctx, query+` ORDER BY started_at DESC LIMIT 1`, args...).
		Scan(&view.ID, &view.Status, &view.Error, &view.StartedAt, &view.FinishedAt, &view.CardsDone, &view.FilesDone, &rawBoards)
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

// startTrelloImport records the import and starts its background job. Who may create boards in
// which team is checked again for every board when it is written; the check here only answers
// early.
func (s *Server) startTrelloImport(w http.ResponseWriter, r *http.Request, me *user) error {
	var body struct {
		Boards []struct {
			TrelloID string `json:"trello_id"`
			// TeamID is the team to create the board in; null creates a personal board.
			TeamID *string `json:"team_id"`
		} `json:"boards"`
		Mapping map[string]*string `json:"mapping"`
	}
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
		if board.TeamID != nil && !isUUID(*board.TeamID) {
			return errNotFound
		}
		states[i] = importBoardState{TrelloID: board.TrelloID, TeamID: board.TeamID, State: boardPending, Warnings: []string{}}
	}
	client, err := s.trelloClientFor(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	rawBoards, err := json.Marshal(states)
	if err != nil {
		return err
	}
	var importID string
	err = s.db.QueryRow(r.Context(), `INSERT INTO trello_imports (user_id, status, boards) VALUES ($1, 'running', $2) RETURNING id`,
		me.ID, rawBoards).Scan(&importID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return newError(http.StatusConflict, "an import of yours is still running")
	}
	if err != nil {
		return err
	}

	job := &trelloImportJob{s: s, id: importID, userID: me.ID, client: client, mapping: mapping, boards: states, downloadBudget: maxDownloadBytesPerImport}
	// The job outlives the request: it ends with the server, not with the browser tab.
	go job.run(s.ctx)
	view, err := s.loadTrelloImport(r.Context(), me.ID, importID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, view)
	return nil
}

// failInterruptedTrelloImports marks imports that were running when the server stopped as failed,
// and drops the tokens of their owners: nothing resumes them.
func (s *Server) failInterruptedTrelloImports(ctx context.Context) {
	_, err := s.db.Exec(ctx,
		`WITH interrupted AS (
		     UPDATE trello_imports SET status = 'failed', error = 'The server restarted during the import.', finished_at = now()
		     WHERE status = 'running' RETURNING user_id)
		 DELETE FROM trello_connections WHERE user_id IN (SELECT user_id FROM interrupted)`)
	if err != nil {
		log.Error().Err(err).Msg("mark interrupted Trello imports as failed")
	}
}

// trelloImportJob imports the chosen boards one after the other, each in its own transaction,
// and keeps its progress in the trello_imports row. Only the job's goroutine touches its fields.
type trelloImportJob struct {
	s      *Server
	id     string
	userID string
	client *trello.Client
	// mapping is one Trello member to Lanes user mapping for all boards.
	mapping        map[string]string
	boards         []importBoardState
	cardsDone      int
	filesDone      int
	downloadBudget int64
}

func (j *trelloImportJob) run(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error().Any("panic", recovered).Msg("Trello import crashed")
			j.finish(context.WithoutCancel(ctx), "failed", "The import stopped unexpectedly.")
		}
	}()
	for i := range j.boards {
		if ctx.Err() != nil {
			j.finish(context.WithoutCancel(ctx), "failed", "The server stopped during the import.")
			return
		}
		j.importBoard(ctx, &j.boards[i])
	}
	j.finish(ctx, "done", "")
}

// save writes the progress; the page polls it.
func (j *trelloImportJob) save(ctx context.Context) {
	rawBoards, err := json.Marshal(j.boards)
	if err == nil {
		_, err = j.s.db.Exec(ctx, `UPDATE trello_imports SET boards = $2, cards_done = $3, files_done = $4 WHERE id = $1`,
			j.id, rawBoards, j.cardsDone, j.filesDone)
	}
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Str("import", j.id).Msg("save Trello import progress")
	}
}

// finish ends the import and drops the stored token: it has served its purpose.
func (j *trelloImportJob) finish(ctx context.Context, status, message string) {
	j.save(ctx)
	_, err := j.s.db.Exec(ctx,
		`WITH ended AS (UPDATE trello_imports SET status = $2, error = $3, finished_at = now() WHERE id = $1)
		 DELETE FROM trello_connections WHERE user_id = $4`, j.id, status, message, j.userID)
	if err != nil {
		log.Error().Err(err).Str("import", j.id).Msg("finish Trello import")
	}
}

func (j *trelloImportJob) importBoard(ctx context.Context, board *importBoardState) {
	board.State = boardRunning
	j.save(ctx)

	fail := func(message string, err error) {
		log.Error().Err(err).Str("import", j.id).Str("trello_board", board.TrelloID).Msg(message)
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			message = apiErr.message
		}
		board.State, board.Error = boardFailed, message
		j.save(ctx)
	}

	export, err := j.client.Export(ctx, board.TrelloID)
	if err != nil {
		fail("Could not read the board from Trello.", err)
		return
	}
	board.Name, board.Cards = clipText(export.Name, 200), len(export.Cards)
	j.save(ctx)

	files, fileWarnings := j.downloadFiles(ctx, export, board)
	var plan *trelloimport.Plan
	err = j.s.inTx(ctx, func(tx pgx.Tx) error {
		mapping, leftOut, err := restrictMapping(ctx, tx, j.userID, board.TeamID, j.mapping)
		if err != nil {
			return err
		}
		plan = trelloimport.BuildPlanWithFiles(export, mapping, j.userID, files)
		if leftOut > 0 {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("%d mapped people are not added to this board: they are not members of its team.", leftOut))
		}
		return trelloimport.Import(ctx, tx, plan, importTarget(j.userID, board.TeamID, false))
	})
	if err != nil {
		keys := make([]string, 0, len(files))
		for _, file := range files {
			keys = append(keys, file.StorageKey)
		}
		j.s.removeFiles(context.WithoutCancel(ctx), keys)
		fail("Could not write the board.", err)
		return
	}

	board.State, board.BoardID, board.Name = boardDone, &plan.BoardID, plan.Title
	board.Warnings = append(append([]string{}, plan.Warnings...), fileWarnings...)
	j.cardsDone += board.Cards
	j.save(ctx)
	if board.TeamID != nil || len(plan.BoardMemberIDs) > 0 {
		j.s.sendChatEvent(ctx, "", chatEvent{Type: "channels.changed"})
	} else {
		j.s.sendChatEvent(ctx, "", chatEvent{Type: "channels.changed", UserID: j.userID})
	}
}

// restrictMapping returns the part of the mapping that can be applied to a board of the given
// team (nil: personal) and how many mapped users were left out. It runs in the import
// transaction: for a team it share-locks the team row, like the file import, and requires the
// importer to be a member. Users who do not exist (any more), or are not in the team, are left
// out instead of failing the board.
func restrictMapping(ctx context.Context, tx pgx.Tx, importerID string, teamID *string, mapping map[string]string) (map[string]string, int, error) {
	userIDs := make([]string, 0, len(mapping))
	for _, userID := range mapping {
		if !slices.Contains(userIDs, userID) {
			userIDs = append(userIDs, userID)
		}
	}
	query := `SELECT id FROM users WHERE id = ANY($1::uuid[])`
	args := []any{userIDs}
	if teamID != nil {
		var locked int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR SHARE`, *teamID).Scan(&locked); err != nil {
			return nil, 0, newError(http.StatusNotFound, "the team does not exist")
		}
		var isMember bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)`, *teamID, importerID).Scan(&isMember); err != nil {
			return nil, 0, err
		}
		if !isMember {
			return nil, 0, newError(http.StatusNotFound, "you are not a member of the team")
		}
		query = `SELECT user_id FROM team_members WHERE team_id = $2 AND user_id = ANY($1::uuid[])`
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

// downloadFiles fetches the files attached to the cards that will be imported and stores them.
// A file is left as a link when it is over the upload limit or the import's download budget, or
// when its download fails; the warnings say how many. Trello's announced size is only a first
// check, the file store enforces the limit while reading.
func (j *trelloImportJob) downloadFiles(ctx context.Context, export *trelloimport.Export, board *importBoardState) (map[string]trelloimport.StoredFile, []string) {
	files := map[string]trelloimport.StoredFile{}
	maxFileBytes, err := j.s.maxUploadBytes(ctx, j.s.db)
	if err != nil {
		return files, []string{"Attachment files could not be downloaded."}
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
			if attachment.Bytes > maxFileBytes || attachment.Bytes > j.downloadBudget {
				tooLarge++
				continue
			}
			stored, err := j.downloadFile(ctx, card.ID, attachment, maxFileBytes)
			switch {
			case errors.Is(err, trello.ErrTooLarge) || errors.Is(err, storage.ErrTooLarge):
				tooLarge++
			case err != nil:
				log.Warn().Err(err).Str("import", j.id).Msg("download a Trello attachment")
				failed++
			default:
				files[attachment.ID] = stored
				j.downloadBudget -= stored.Size
				j.filesDone++
				board.Files++
				j.save(ctx)
			}
		}
	}
	var warnings []string
	if tooLarge > 0 {
		warnings = append(warnings, fmt.Sprintf("%d files are larger than the upload limit (%s) or than what one import may download and stay links in the card descriptions.", tooLarge, formatMB(maxFileBytes)))
	}
	if failed > 0 {
		warnings = append(warnings, fmt.Sprintf("%d files could not be downloaded and stay links in the card descriptions.", failed))
	}
	return files, warnings
}

// downloadFile stores one attachment. Like for uploads, the type comes from the file's first
// bytes: neither Trello's claim nor the name is trusted.
func (j *trelloImportJob) downloadFile(ctx context.Context, cardID string, attachment trelloimport.Attachment, maxFileBytes int64) (trelloimport.StoredFile, error) {
	body, err := j.client.Download(ctx, cardID, attachment.ID, attachment.Name, maxFileBytes)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	defer body.Close()
	head := make([]byte, sniffLength)
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return trelloimport.StoredFile{}, err
	}
	head = head[:n]
	contentType, _, _ := strings.Cut(http.DetectContentType(head), ";")
	stored, err := j.s.store.Put(ctx, io.MultiReader(bytes.NewReader(head), body), maxFileBytes, contentType)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	return trelloimport.StoredFile{Name: cleanFilename(attachment.Name), ContentType: contentType, StorageKey: stored.Key, Size: stored.Size}, nil
}

// clipText cuts text to at most maxRunes characters.
func clipText(text string, maxRunes int) string {
	runes := []rune(text)
	return string(runes[:min(len(runes), maxRunes)])
}
