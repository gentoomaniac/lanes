package api

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/trello"
	"github.com/gentoomaniac/lanes/pkg/trelloimport"
)

// maxBoardsPerImport caps one account import; it bounds the work a single request can start.
const maxBoardsPerImport = 50

func (s *Server) registerTrelloBoardRoutes() {
	s.routeAuthed("GET /api/import/trello/boards", peopleOnly(s.listTrelloBoards))
	s.routeAuthed("POST /api/import/trello/members", peopleOnly(s.previewTrelloMembers))
}

// trelloBoardListing is a board of the connected Trello account as offered for selection.
type trelloBoardListing struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	WorkspaceID   *string    `json:"workspace_id"`
	WorkspaceName *string    `json:"workspace_name"`
	LastActivity  *time.Time `json:"last_activity"`
	Closed        bool       `json:"closed"`
	// ImportedBoardID is a Lanes board of the user that came from this Trello board.
	ImportedBoardID *string `json:"imported_board_id"`
}

// trelloAPIError turns a failed Trello call into the error shown to the person.
func trelloAPIError(err error) error {
	switch {
	case errors.Is(err, trello.ErrUnauthorized):
		return newError(http.StatusConflict, "Trello no longer accepts the token: connect your account again")
	case errors.Is(err, trello.ErrNotFound):
		return errNotFound
	}
	log.Warn().Err(err).Msg("call Trello")
	return newError(http.StatusBadGateway, "Trello could not be reached")
}

func (s *Server) listTrelloBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	client, err := s.trelloClientFor(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	boards, err := client.Boards(r.Context())
	if err != nil {
		return trelloAPIError(err)
	}
	trelloIDs := make([]string, len(boards))
	for i, board := range boards {
		trelloIDs[i] = board.ID
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT DISTINCT ON (o.trello_id) o.trello_id, o.board_id
		 FROM trello_objects o
		 WHERE o.kind = 'board' AND o.trello_id = ANY($2) AND `+boardRoleAtLeastSQL("o.board_id", "$1::uuid", roleViewer)+`
		 ORDER BY o.trello_id, o.board_id`, me.ID, trelloIDs)
	if err != nil {
		return err
	}
	imported := map[string]string{}
	for rows.Next() {
		var trelloID, boardID string
		if err := rows.Scan(&trelloID, &boardID); err != nil {
			return err
		}
		imported[trelloID] = boardID
	}
	if err := rows.Err(); err != nil {
		return err
	}

	listing := make([]trelloBoardListing, 0, len(boards))
	for _, board := range boards {
		entry := trelloBoardListing{ID: board.ID, Name: board.Name, LastActivity: board.LastActivity, Closed: board.Closed}
		if board.Workspace != nil {
			entry.WorkspaceID, entry.WorkspaceName = &board.Workspace.ID, &board.Workspace.DisplayName
		}
		if boardID, ok := imported[board.ID]; ok {
			entry.ImportedBoardID = &boardID
		}
		listing = append(listing, entry)
	}
	writeJSON(w, http.StatusOK, listing)
	return nil
}

type previewTrelloMembersRequest struct {
	BoardIDs []string `json:"board_ids"`
}

// previewTrelloMembers lists the people of the chosen boards, once each, with Lanes users that
// might be them: one mapping serves the whole import.
func (s *Server) previewTrelloMembers(w http.ResponseWriter, r *http.Request, me *user) error {
	var body previewTrelloMembersRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if len(body.BoardIDs) == 0 || len(body.BoardIDs) > maxBoardsPerImport {
		return badRequest("choose between 1 and 50 boards")
	}
	client, err := s.trelloClientFor(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	var members []trelloimport.Member
	for _, boardID := range body.BoardIDs {
		boardMembers, err := client.BoardMembers(r.Context(), boardID)
		if err != nil {
			return trelloAPIError(err)
		}
		for _, member := range boardMembers {
			if !slices.ContainsFunc(members, func(known trelloimport.Member) bool { return known.ID == member.ID }) {
				members = append(members, member)
			}
		}
	}
	suggestions, err := s.suggestUsers(r, members)
	if err != nil {
		return err
	}
	preview := make([]trelloMemberPreview, 0, len(members))
	for _, member := range members {
		preview = append(preview, trelloMemberPreview{
			ID: member.ID, FullName: member.FullName, Username: member.Username,
			Suggestions: append([]suggestedUser{}, suggestions[member.ID]...),
		})
	}
	writeJSON(w, http.StatusOK, preview)
	return nil
}
