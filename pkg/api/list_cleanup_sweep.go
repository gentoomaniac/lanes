package api

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// The sweep of the clean-ups of the lists: now and then it archives the cards that have been in a
// list for longer than the list's clean-up says: on a personal board with the rights of the person
// who saved it, on a team board as the team. See "List automation", "Clean-up after N days" and
// "Team-owned automation" in docs/design.md, which also say why every check is made again under
// the board lock.

const (
	listCleanupInterval = time.Hour
	// listCleanupCardsPerBoard is how many cards a round archives on one board, so that a board
	// with a thousand old cards cannot keep the others waiting.
	listCleanupCardsPerBoard = 50
	// defaultListCleanupBoardTimeout bounds the transaction of one board, its lock waits included
	// (Server.listCleanupBoardTimeout, which tests shorten). It is short so that boards that somebody holds locked cannot use up the run: three of them take 9
	// seconds of the 30.
	defaultListCleanupBoardTimeout = 3 * time.Second
)

// listCleanupSettersSQL selects the people whose rights the clean-ups of a board run with, none
// for a team board. A transaction that may archive its cards locks them, see listCleanupPlan.
const listCleanupSettersSQL = `SELECT DISTINCT k.updated_by::text FROM list_cleanups k JOIN lists l ON l.id = k.list_id
	JOIN boards b ON b.id = l.board_id WHERE l.board_id = $1 AND b.owner_team_id IS NULL`

// listCleanupBoardsSQL finds the boards that have cards past their list's days: the board the sweep
// asked longest ago first (one it never asked comes before all others), then the most overdue. So a
// board that is always blocked is tried again only after the others. A day is 24 hours exactly.
// $1 is the lowest role that may archive, $2 the boards left out. It is a read without a lock and
// only a hint: the transaction of the board decides, with the same conditions.
var listCleanupBoardsSQL = `
	SELECT k.board_id::text
	FROM (SELECT k.list_id, k.days, k.last_attempt_at, l.board_id    -- once per clean-up, not per card
	      FROM list_cleanups k JOIN lists l ON l.id = k.list_id JOIN boards b ON b.id = l.board_id
	      JOIN users u ON u.id = k.updated_by
	      WHERE NOT l.archived AND NOT b.archived AND NOT b.is_template AND b.kind = 'board'
	        AND NOT (` + automationPausedSQL("k", "b", "u", "$1") + `)
	        AND l.board_id <> ALL($2::uuid[])) k
	JOIN cards c ON c.list_id = k.list_id AND NOT c.archived AND NOT c.is_template
	            AND c.list_entered_at < now() - make_interval(hours => 24 * k.days)
	GROUP BY k.board_id
	ORDER BY min(coalesce(k.last_attempt_at, '-infinity')), min(c.list_entered_at + make_interval(hours => 24 * k.days)), k.board_id`

// overdueCardsSQL selects, under the board lock, the cards the clean-ups of the board archive now,
// the oldest first. $1 is the board, $2 the lowest role that may archive, $3 the cap. Every
// condition is decided here again: on a personal board the setter is active and an editor, on a
// team board the clean-up needs no review, the list and the board are open, the board is no
// template and no inbox, and the card is still past the days.
var overdueCardsSQL = `
	WITH active AS (    -- once per clean-up, not per card
	  SELECT k.list_id, k.days, b.owner_team_id IS NOT NULL AS is_team,
	         k.created_by::text AS created_by, c.name AS created_by_name, k.updated_by::text AS updated_by, u.name AS updated_by_name
	  FROM list_cleanups k JOIN lists l ON l.id = k.list_id JOIN boards b ON b.id = l.board_id
	  JOIN users u ON u.id = k.updated_by JOIN users c ON c.id = k.created_by
	  WHERE l.board_id = $1 AND NOT l.archived AND NOT b.archived AND NOT b.is_template
	    AND b.kind = 'board' AND NOT (` + automationPausedSQL("k", "b", "u", "$2") + `)
	)
	SELECT c.id::text, c.list_id::text, a.days, a.is_team, a.created_by, a.created_by_name, a.updated_by, a.updated_by_name
	FROM active a JOIN cards c ON c.list_id = a.list_id
	WHERE NOT c.archived AND NOT c.is_template AND c.list_entered_at < now() - make_interval(hours => 24 * a.days)
	ORDER BY c.list_entered_at, c.id LIMIT $3`

// runListCleanups sweeps once at start and then every listCleanupInterval until ctx ends. A run
// ends after jobRunTimeout; what it did not reach, the next run does.
func (s *Server) runListCleanups(ctx context.Context) {
	ticker := time.NewTicker(listCleanupInterval)
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, jobRunTimeout)
		err := s.sweepListCleanups(runCtx)
		cancel()
		if ctx.Err() == nil {
			s.metrics.jobRan("list clean-up", resultOf(err))
			if err != nil {
				log.Error().Err(err).Msg("list clean-up")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweepListCleanups works in rounds until no board has a card to archive or ctx ends. A round
// takes each board that has some once and archives at most listCleanupCardsPerBoard of its cards.
func (s *Server) sweepListCleanups(ctx context.Context) error {
	var dropped []string
	for ctx.Err() == nil {
		boards, finished, err := s.listCleanupRound(ctx, dropped)
		if err != nil {
			return err
		}
		if len(boards) == 0 {
			return nil
		}
		dropped = append(dropped, finished...)
	}
	return nil
}

// listCleanupRound archives on each board that has overdue cards, except those in dropped. It
// returns the boards it worked on and those of them that are finished for this run: they had less
// than the cap to give, or they failed (and the failure is logged), so that asking again would
// only repeat the work.
func (s *Server) listCleanupRound(ctx context.Context, dropped []string) (boards, finished []string, err error) {
	rows, err := s.db.Query(ctx, listCleanupBoardsSQL, int(roleEditor), uuidArray(dropped))
	if err != nil {
		return nil, nil, endedOrFailed(ctx, err)
	}
	boards, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, nil, endedOrFailed(ctx, err)
	}
	for _, boardID := range boards {
		if err := s.markListCleanupAttempt(ctx, boardID); err != nil {
			if ctx.Err() == nil {
				log.Error().Err(err).Str("board", boardID).Msg("list clean-up attempt of a board")
			}
			finished = append(finished, boardID)
			continue
		}
		archived, err := s.cleanUpListBoard(ctx, boardID)
		if err != nil && ctx.Err() == nil {
			log.Error().Err(err).Str("board", boardID).Msg("list clean-up of a board")
		}
		if err != nil || archived < listCleanupCardsPerBoard {
			finished = append(finished, boardID)
		}
	}
	return boards, finished, nil
}

// markListCleanupAttempt sets last_attempt_at of the board's clean-ups before the attempt, in a
// statement of its own, so that a board that blocks or fails is asked after the others next time and
// a timeout of the board's transaction does not take the mark back. It runs under the same short
// timeout and skips the rows that somebody holds locked (a save, a delete) instead of waiting for
// them: such a board is being changed, and the run goes on with the others.
func (s *Server) markListCleanupAttempt(ctx context.Context, boardID string) error {
	ctx, cancel := context.WithTimeout(ctx, s.boardTimeout(boardID))
	defer cancel()
	_, err := s.db.Exec(ctx,
		`UPDATE list_cleanups SET last_attempt_at = now() WHERE list_id IN (
		   SELECT k.list_id FROM list_cleanups k JOIN lists l ON l.id = k.list_id WHERE l.board_id = $1
		   FOR UPDATE OF k SKIP LOCKED)`, boardID)
	return err
}

// boardTimeout is how long the sweep works on one board.
func (s *Server) boardTimeout(boardID string) time.Duration {
	if s.listCleanupBoardTimeout == nil {
		return defaultListCleanupBoardTimeout
	}
	return s.listCleanupBoardTimeout(boardID)
}

// endedOrFailed is nil for the error of a run that ran out of time, which is no failure.
func endedOrFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// listCleanupPlan returns the plan function of inTxReplanned for a transaction that may archive
// cards of the board (the people of the clean-ups are only known by reading them), and the check
// the transaction's callback starts with. The board is locked whenever it exists, also when it has
// no clean-up yet: a clean-up saved meanwhile is then seen under the lock, where the setters are
// read again, and a changed set is errPlanStale, which plans again with the new setter locked. The
// check says whether the board has any clean-up under the locks; if not, there is nothing to do.
// The setters of a personal board are locked FOR SHARE, so that a deactivation (which locks the user
// FOR UPDATE) either waits for the run or comes first; a team board has none, and the board lock is
// all its clean-ups need.
func (s *Server) listCleanupPlan(ctx context.Context, boardID string) (plan func() (txPlan, error), requireSameSetters func(tx pgx.Tx) (hasCleanups bool, err error)) {
	var plannedSetters []string
	plan = func() (txPlan, error) {
		var isBoardThere bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM boards WHERE id = $1)`, boardID).Scan(&isBoardThere); err != nil {
			return txPlan{}, err
		}
		if !isBoardThere {
			plannedSetters = nil
			return txPlan{}, nil
		}
		var err error
		if plannedSetters, err = queryIDs(ctx, s.db, listCleanupSettersSQL, boardID); err != nil {
			return txPlan{}, err
		}
		setters := rowLocks{}
		for _, userID := range plannedSetters {
			setters[userID] = lockShare
		}
		return txPlan{Users: setters}.readBoards(boardID), nil
	}
	requireSameSetters = func(tx pgx.Tx) (hasCleanups bool, err error) {
		if err := requireSameIDs(ctx, tx, plannedSetters, listCleanupSettersSQL, boardID); err != nil {
			return false, err
		}
		// Not len(plannedSetters) > 0: a team board has clean-ups and no setters.
		err = tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM list_cleanups k JOIN lists l ON l.id = k.list_id WHERE l.board_id = $1)`, boardID).Scan(&hasCleanups)
		return hasCleanups, err
	}
	return plan, requireSameSetters
}

// cleanUpListBoard archives up to listCleanupCardsPerBoard overdue cards of the board in one
// transaction, in the global lock order, and returns how many. It has no actor of its own: the cards
// are archived as the people who set the clean-ups, which the selection checks under the lock, or
// as the team.
func (s *Server) cleanUpListBoard(ctx context.Context, boardID string) (archived int, err error) {
	// The timeout also ends the wait for the plan's locks, which is where a board held by somebody
	// else hurts; a statement_timeout set inside the transaction would come after them.
	ctx, cancel := context.WithTimeout(withoutAuthentication(ctx), s.boardTimeout(boardID))
	defer cancel()
	plan, requireSameSetters := s.listCleanupPlan(ctx, boardID)
	err = s.inTxReplanned(ctx, plan, func(tx pgx.Tx) error {
		hasCleanups, err := requireSameSetters(tx)
		if err != nil || !hasCleanups {
			return err
		}
		archived, err = archiveOverdueCards(ctx, tx, boardID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return archived, nil
}

// overdueCard is a card a clean-up archives, with the clean-up's days and who it acts as.
type overdueCard struct {
	id, listID string
	days       int
	actor      automationActor
}

// archiveOverdueCards archives the cards overdueCardsSQL selects like a manual archive does, minus
// the watchers' notices: a sweep archives everything that is overdue, which could be a thousand
// cards on the first run, and nobody asked for each card to go. Each card keeps its card_archived
// entry (the archive lane reads it); one automation_ran entry per list says what the run did.
func archiveOverdueCards(ctx context.Context, tx pgx.Tx, boardID string) (int, error) {
	rows, err := tx.Query(ctx, overdueCardsSQL, boardID, int(roleEditor), listCleanupCardsPerBoard)
	if err != nil {
		return 0, err
	}
	cards, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (card overdueCard, err error) {
		var isTeam bool
		var createdBy, updatedBy automationAuthor
		err = row.Scan(&card.id, &card.listID, &card.days, &isTeam, &createdBy.ID, &createdBy.Name, &updatedBy.ID, &updatedBy.Name)
		card.actor = newAutomationActor(isTeam, createdBy, updatedBy)
		return card, err
	})
	if err != nil || len(cards) == 0 {
		return 0, err
	}
	cardIDs := make([]string, len(cards))
	for i, card := range cards {
		cardIDs[i] = card.id
	}
	if _, err := tx.Exec(ctx, `UPDATE cards SET archived = true, updated_at = now() WHERE id = ANY($1::uuid[])`, cardIDs); err != nil {
		return 0, err
	}

	// A list's cards share one clean-up, so one actor and one number of days.
	type listSummary struct {
		actor          automationActor
		days, archived int
	}
	summaries := map[string]*listSummary{}
	var listIDs []string
	for _, card := range cards {
		err := recordActivity(ctx, tx, activityEntry{
			BoardID: &boardID, CardID: &card.id, ActorID: card.actor.id, Kind: activityCardArchived, NoWatchers: true,
			Data: card.actor.stamp(map[string]any{"automation_list_id": card.listID, "days": card.days}, card.listID),
		})
		if err != nil {
			return 0, err
		}
		// No client id: nobody's tab made the change, so every open board refetches.
		if err := emitBoardEvent(ctx, tx, "", event{BoardID: boardID, Type: eventCardUpdated, CardID: card.id}); err != nil {
			return 0, err
		}
		summary, isKnown := summaries[card.listID]
		if !isKnown {
			summary = &listSummary{actor: card.actor, days: card.days}
			summaries[card.listID] = summary
			listIDs = append(listIDs, card.listID)
		}
		summary.archived++
	}
	for _, listID := range listIDs {
		summary := summaries[listID]
		err := recordActivity(ctx, tx, activityEntry{
			BoardID: &boardID, ActorID: summary.actor.id, Kind: activityAutomationRan,
			Data: summary.actor.stamp(map[string]any{"list_id": listID, "cleanup": map[string]any{"days": summary.days}, "archived": summary.archived}, listID),
		})
		if err != nil {
			return 0, err
		}
	}
	return len(cards), nil
}
