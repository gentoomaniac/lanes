package api

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

const (
	// recentBoardsShown is how many boards the home page's "Recently viewed" section has.
	recentBoardsShown = 5
	// boardVisitsKept is how many visits are stored per user; older ones are dropped on write.
	boardVisitsKept = 20
	// boardVisitInterval is the least time between two writes for one user and board, so that
	// reloading a board does not write every time.
	boardVisitInterval = time.Minute
)

// recordBoardVisit notes that the user opened the board. Only people record: a request without an
// account, with an API token or from a bot is no visit. A failed write is only logged, it must not fail the view.
func (s *Server) recordBoardVisit(ctx context.Context, me *user, boardID string) {
	if me == nil || me.IsBot || authOf(ctx).usesToken() {
		return
	}
	var isRecorded bool
	err := s.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM board_visits WHERE user_id = $1 AND board_id = $2 AND visited_at > now() - $3::interval)`,
		me.ID, boardID, boardVisitInterval).Scan(&isRecorded)
	if err == nil && isRecorded {
		return
	}
	// The user row is locked FOR NO KEY UPDATE, so one user's visit writes run one after the other
	// and the trim below cannot race with another trim. The insert takes a KEY SHARE on the board
	// row, which waits for a writer that holds the board FOR UPDATE; no board lock is taken.
	err = s.inTxPlanned(ctx, txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		// The throttle is part of the upsert, so that two views in the same minute write once.
		if _, err := tx.Exec(ctx,
			`INSERT INTO board_visits (user_id, board_id) VALUES ($1, $2)
			 ON CONFLICT (user_id, board_id) DO UPDATE SET visited_at = now()
			 WHERE board_visits.visited_at < now() - $3::interval`,
			me.ID, boardID, boardVisitInterval); err != nil {
			return err
		}
		// SKIP LOCKED: a row that a cascading delete holds is going away anyway, and waiting for it
		// could cross that delete, which locks visit rows in the order of its boards.
		_, err := tx.Exec(ctx,
			`DELETE FROM board_visits WHERE (user_id, board_id) IN
			 (SELECT user_id, board_id FROM board_visits WHERE user_id = $1
			  ORDER BY visited_at DESC OFFSET $2 FOR UPDATE SKIP LOCKED)`,
			me.ID, boardVisitsKept)
		if err != nil {
			return err
		}
		// The recent boards of the visitor's other tabs changed; nobody else's did.
		return emitOverviewHints(ctx, tx, eventOverviewVisited, overviewAudience{UserIDs: []string{me.ID}})
	})
	if err != nil {
		log.Warn().Err(err).Str("user", me.ID).Msg("recording a board visit failed")
	}
}

// recentBoards returns the boards the user opened last that are still open and readable by
// them, newest first. The access check is made now, so a board the user lost access to is gone.
func (s *Server) recentBoards(ctx context.Context, userID string) ([]board, error) {
	rows, err := s.db.Query(ctx,
		`SELECT `+boardColumns+`
		 FROM board_visits v JOIN boards b ON b.id = v.board_id
		 WHERE v.user_id = $1::uuid AND NOT b.archived AND `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader)+`
		 ORDER BY v.visited_at DESC
		 LIMIT $2`, userID, recentBoardsShown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	boards := []board{}
	for rows.Next() {
		b, err := scanBoard(rows)
		if err != nil {
			return nil, err
		}
		boards = append(boards, b)
	}
	return boards, rows.Err()
}
