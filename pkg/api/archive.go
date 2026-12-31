package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	defaultArchivePage = 50
	maxArchivePage     = 200
	// legacyArchiveLimit caps each kind in the answer without kind, which is not paged.
	legacyArchiveLimit = 1000
)

// archivedBy is who archived a card, taken from the activity log.
type archivedBy struct {
	UserID      string    `json:"user_id"`
	Name        string    `json:"name"`
	AvatarColor string    `json:"avatar_color"`
	AvatarURL   *string   `json:"avatar_url"`
	Bot         *botBadge `json:"bot"`
}

// archivedCard is an archived card with where it came from and when it was archived.
type archivedCard struct {
	cardSummary
	ListTitle string `json:"list_title"`
	// ArchivedAt is the time of the last card_archived activity, else of the last change; the
	// activity is only read for those the board's activity setting lets see it.
	ArchivedAt time.Time `json:"archived_at"`
	// ArchivedBy is null when the activity log has no entry or its user is gone, and for a card that
	// the clean-up of a team board's list archived.
	ArchivedBy *archivedBy `json:"archived_by"`
	// ArchivedByCleanupListID is the list whose clean-up archived the card when nobody did (a team
	// board's automation has no actor); the list may be gone, which the client reads as a clean-up
	// of some list.
	ArchivedByCleanupListID *string `json:"archived_by_cleanup_list_id" doc:"The list whose clean-up archived the card, for a card that the clean-up of a team board's list archived: archived_by is null then. Null otherwise."`
}

// archivedList is an archived list; CardCount counts all of its cards.
type archivedList struct {
	list
	CardCount int `json:"card_count"`
}

// archivedPage is one page of archived cards or lists, whichever kind was asked for. Next is
// the cursor of the following page, null on the last one.
type archivedPage struct {
	Lists []archivedList `json:"lists"`
	Cards []archivedCard `json:"cards"`
	Next  *string        `json:"next"`
	// Truncated is set when the answer without kind was cut at legacyArchiveLimit lists or cards; page with kind to get the rest.
	Truncated bool `json:"truncated"`
}

func (s *Server) registerArchiveRoutes() {
	s.routePublicRead("GET /api/boards/{id}/archived", s.getArchived)
}

// getArchived returns the archived cards and lists of a board. With kind=cards or kind=lists it
// is one page of that kind, for the archive lane and panel; without kind it is everything, as it
// was before paging: the archived lists and the archived cards, including the cards of archived
// lists, at most legacyArchiveLimit of each (then truncated is true). Cards come newest archived first, lists by position.
func (s *Server) getArchived(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	role, err := s.requireBoardRole(r.Context(), me, boardID, roleReader)
	if err != nil {
		return err
	}
	showsArchiver, err := canSeeBoardActivity(r.Context(), s.db, boardID, role)
	if err != nil {
		return err
	}
	query := r.URL.Query()
	limit, err := pageLimit(r, defaultArchivePage, maxArchivePage)
	if err != nil {
		return err
	}
	titlePattern := "%" + escapeLike(strings.TrimSpace(query.Get("q"))) + "%"
	before := query.Get("before")

	page := archivedPage{Lists: []archivedList{}, Cards: []archivedCard{}}
	switch query.Get("kind") {
	case "cards":
		page.Cards, page.Next, err = s.archivedCards(r, boardID, titlePattern, before, limit, false, showsArchiver)
	case "lists":
		page.Lists, page.Next, err = s.archivedLists(r, boardID, titlePattern, before, limit)
	case "":
		var moreLists, moreCards *string
		if page.Lists, moreLists, err = s.archivedLists(r, boardID, "%", "", legacyArchiveLimit); err == nil {
			page.Cards, moreCards, err = s.archivedCards(r, boardID, "%", "", legacyArchiveLimit, true, showsArchiver)
		}
		page.Truncated = moreLists != nil || moreCards != nil
	default:
		return badRequest("kind must be cards or lists")
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// archivedCards pages by (archived_at, id); the cursor is "<archived_at>,<id>".
func (s *Server) archivedCards(r *http.Request, boardID, titlePattern, before string, limit int, withCardsOfArchivedLists, showsArchiver bool) ([]archivedCard, *string, error) {
	var beforeAt *time.Time
	var beforeID *string
	if before != "" {
		rawAt, rawID, ok := strings.Cut(before, ",")
		at, atErr := time.Parse(time.RFC3339Nano, rawAt)
		id, idErr := parseID(rawID)
		if !ok || atErr != nil || idErr != nil {
			return nil, nil, badRequest("invalid before")
		}
		beforeAt, beforeID = &at, &id
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT page.id, page.list_title, page.archived_at, u.id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, page.cleanup_list_id
		 FROM (
		   SELECT id, list_title, archived_at, archiver_id, cleanup_list_id FROM (
		     SELECT c.id, l.title AS list_title, coalesce(CASE WHEN $7 THEN ar.created_at END, c.updated_at) AS archived_at,
		            CASE WHEN $7 THEN ar.user_id END AS archiver_id,
		            CASE WHEN $7 AND ar.user_id IS NULL THEN ar.automation_list_id END AS cleanup_list_id
		     FROM cards c JOIN lists l ON l.id = c.list_id
		     LEFT JOIN LATERAL (SELECT a.created_at, a.user_id, a.data->>'automation_list_id' AS automation_list_id FROM activity a
		                        WHERE a.card_id = c.id AND a.kind = `+activityCardArchived.sql()+`
		                        ORDER BY a.created_at DESC, a.id DESC LIMIT 1) ar ON true
		     WHERE c.board_id = $1 AND (c.archived OR ($6 AND l.archived)) AND c.title ILIKE $2
		   ) found
		   WHERE $3::timestamptz IS NULL OR (archived_at, id) < ($3, $4::uuid)
		   ORDER BY archived_at DESC, id DESC LIMIT $5
		 ) page LEFT JOIN users u ON u.id = page.archiver_id
		 ORDER BY page.archived_at DESC, page.id DESC`,
		boardID, titlePattern, beforeAt, beforeID, limit+1, withCardsOfArchivedLists, showsArchiver)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	cards := []archivedCard{}
	for rows.Next() {
		var card archivedCard
		var by archivedBy
		var userID, name, color *string
		if err := rows.Scan(&card.ID, &card.ListTitle, &card.ArchivedAt, &userID, &name, &color, &by.AvatarURL, &card.ArchivedByCleanupListID); err != nil {
			return nil, nil, err
		}
		if userID != nil {
			by.UserID, by.Name, by.AvatarColor = *userID, *name, *color
			card.ArchivedBy = &by
		}
		cards = append(cards, card)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	err = attachBotBadges(r.Context(), s.db, viewerOf(r.Context()), cards, func(card *archivedCard) (string, **botBadge) {
		if card.ArchivedBy == nil {
			return "", nil
		}
		return card.ArchivedBy.UserID, &card.ArchivedBy.Bot
	})
	if err != nil {
		return nil, nil, err
	}

	var next *string
	if len(cards) > limit {
		cards = cards[:limit]
		last := cards[limit-1]
		cursor := last.ArchivedAt.UTC().Format(time.RFC3339Nano) + "," + last.ID
		next = &cursor
	}
	ids := make([]string, len(cards))
	for i, card := range cards {
		ids[i] = card.ID
	}
	s.pause(r.Context())
	// The ids were selected on the board: a card that moved to another board since (restored and
	// moved) is not this board's to show, and the summary query leaves it out.
	summaries, err := queryCards(r.Context(), s.db, `c.id::text = ANY($1) AND c.board_id = $2`, ids, boardID)
	if err != nil {
		return nil, nil, err
	}
	summaryByID := make(map[string]cardSummary, len(summaries))
	for _, summary := range summaries {
		summaryByID[summary.ID] = summary
	}
	onBoard := cards[:0]
	for _, card := range cards {
		if summary, isThere := summaryByID[card.ID]; isThere {
			card.cardSummary = summary
			onBoard = append(onBoard, card)
		}
	}
	return onBoard, next, nil
}

// archivedLists pages by (position, id); the cursor is "<position>,<id>".
func (s *Server) archivedLists(r *http.Request, boardID, titlePattern, before string, limit int) ([]archivedList, *string, error) {
	var beforePosition *float64
	var beforeID *string
	if before != "" {
		rawPosition, rawID, ok := strings.Cut(before, ",")
		position, positionErr := strconv.ParseFloat(rawPosition, 64)
		id, idErr := parseID(rawID)
		if !ok || positionErr != nil || idErr != nil {
			return nil, nil, badRequest("invalid before")
		}
		beforePosition, beforeID = &position, &id
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT l.id, l.title, l.position, l.archived, l.is_done,
		        (SELECT count(*) FROM cards c WHERE c.list_id = l.id)
		 FROM lists l
		 WHERE l.board_id = $1 AND l.archived AND l.title ILIKE $2
		   AND ($3::float8 IS NULL OR (l.position, l.id) > ($3, $4::uuid))
		 ORDER BY l.position, l.id LIMIT $5`,
		boardID, titlePattern, beforePosition, beforeID, limit+1)
	if err != nil {
		return nil, nil, err
	}
	lists, err := pgx.CollectRows(rows, pgx.RowToStructByPos[archivedList])
	if err != nil {
		return nil, nil, err
	}
	var next *string
	if len(lists) > limit {
		lists = lists[:limit]
		last := lists[limit-1]
		cursor := strconv.FormatFloat(last.Position, 'g', -1, 64) + "," + last.ID
		next = &cursor
	}
	return lists, next, nil
}
