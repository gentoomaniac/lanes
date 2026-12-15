package api

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// cardSummary is a card as shown on the board: no description text, no comments.
type cardSummary struct {
	ID             string     `json:"id"`
	ListID         string     `json:"list_id"`
	Title          string     `json:"title"`
	Position       float64    `json:"position"`
	HasDescription bool       `json:"has_description"`
	DueAt          *time.Time `json:"due_at"`
	DueComplete    bool       `json:"due_complete"`
	StartAt        *time.Time `json:"start_at"`
	CoverColor     *string    `json:"cover_color"`
	Archived       bool       `json:"archived"`
	LabelIDs       []string   `json:"label_ids"`
	MemberIDs      []string   `json:"member_ids"`
	ChecklistTotal int        `json:"checklist_total"`
	ChecklistDone  int        `json:"checklist_done"`
	CommentCount   int        `json:"comment_count"`
}

// queryCards returns card summaries ordered by position. where is a constant SQL condition on
// c (cards) and l (their lists) with the arguments as $1...
func (s *Server) queryCards(ctx context.Context, where string, args ...any) ([]cardSummary, error) {
	rows, err := s.db.Query(ctx,
		`SELECT c.id, c.list_id, c.title, c.position, c.description <> '', c.due_at, c.due_complete, c.start_at,
		        c.cover_color, c.archived,
		        coalesce((SELECT array_agg(label_id::text) FROM card_labels WHERE card_id = c.id), '{}'),
		        coalesce((SELECT array_agg(user_id::text) FROM card_members WHERE card_id = c.id), '{}'),
		        (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		          WHERE cl.card_id = c.id),
		        (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		          WHERE cl.card_id = c.id AND ci.done),
		        (SELECT count(*) FROM comments WHERE card_id = c.id)
		 FROM cards c JOIN lists l ON l.id = c.list_id
		 WHERE `+where+` ORDER BY c.position`, args...)
	if err != nil {
		return nil, err
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardSummary])
	if cards == nil {
		cards = []cardSummary{}
	}
	return cards, err
}
