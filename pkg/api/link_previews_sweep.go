package api

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// sweepLinkPreviews catches up with what the immediate queueing misses: cards that existed before
// previews did, imported cards, expired previews and previews that were dropped from a full
// queue (archived cards and boards are skipped); it also deletes previews that no card links to
// any more.
func (s *Server) sweepLinkPreviews(ctx context.Context) {
	if !s.workOutCardLinks(ctx) {
		return
	}
	s.deletePreviewsOfDisabledBoards(ctx)
	if enabled, err := linkPreviewsEnabled(ctx, s.db); err != nil || !enabled {
		return
	}
	s.queueJobs(ctx,
		`SELECT DISTINCT c.board_id, u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) AS u(url)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE p.url IS NULL AND `+liveCardSQL+` LIMIT `+strconv.Itoa(linkPreviewSweepBatch))
	// The index on expires_at finds the expired ones.
	s.queueJobs(ctx,
		`SELECT p.board_id, p.url FROM link_previews p WHERE p.expires_at < now()
		   AND EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url] AND `+liveCardSQL+`)
		 ORDER BY p.expires_at LIMIT `+strconv.Itoa(linkPreviewSweepBatch))

	rows, err := s.db.Query(ctx,
		`DELETE FROM link_previews p WHERE p.fetched_at < $1
		   AND NOT EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url])
		 RETURNING coalesce(p.image_key, ''), coalesce(p.favicon_key, '')`, time.Now().Add(-unusedPreviewGrace))
	if err != nil {
		log.Error().Err(err).Msg("delete unused link previews")
		return
	}
	keys, err := collectFileKeys(rows)
	if err != nil {
		log.Error().Err(err).Msg("delete unused link previews")
		return
	}
	s.removeFiles(ctx, keys)
}

// deletePreviewsOfDisabledBoards deletes the cached previews and pictures of the boards that
// turned previews off, a batch at a time so that a big board holds no long transaction. A board
// that is switched on again meanwhile keeps what is left, because each batch looks at the flag.
func (s *Server) deletePreviewsOfDisabledBoards(ctx context.Context) {
	for {
		rows, err := s.db.Query(ctx,
			`DELETE FROM link_previews p WHERE (p.board_id, p.url) IN (
			   SELECT q.board_id, q.url FROM link_previews q JOIN boards b ON b.id = q.board_id
			   WHERE NOT b.link_previews_enabled LIMIT `+strconv.Itoa(linkPreviewSweepBatch)+`)
			   AND EXISTS (SELECT 1 FROM boards b WHERE b.id = p.board_id AND NOT b.link_previews_enabled)
			 RETURNING coalesce(p.image_key, ''), coalesce(p.favicon_key, '')`)
		if err != nil {
			log.Error().Err(err).Msg("delete the link previews of boards that turned them off")
			return
		}
		keyPairs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ImageKey, FaviconKey string }])
		if err != nil {
			log.Error().Err(err).Msg("delete the link previews of boards that turned them off")
			return
		}
		var keys []string
		for _, pair := range keyPairs {
			keys = append(keys, pair.ImageKey, pair.FaviconKey)
		}
		s.removeFiles(ctx, nonEmpty(keys))
		if len(keyPairs) < linkPreviewSweepBatch {
			return
		}
	}
}

// workOutCardLinks fills link_urls of the cards that have none yet. It returns false when the
// database failed; a card deleted meanwhile is skipped. Each card is worked out under its board's
// lock, from the text and dismissals as they are then: a dismissal that committed since the card
// was found is not overwritten with stale addresses.
func (s *Server) workOutCardLinks(ctx context.Context) bool {
	for {
		rows, err := s.db.Query(ctx, `SELECT id, board_id FROM cards WHERE link_urls IS NULL LIMIT $1`, linkPreviewSweepBatch)
		if err != nil {
			log.Error().Err(err).Msg("find cards without link addresses")
			return false
		}
		cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, BoardID string }])
		if err != nil || len(cards) == 0 {
			return err == nil
		}
		for _, card := range cards {
			err := s.inBoardTx(ctx, card.BoardID, func(tx pgx.Tx) error {
				// A card moved to another board since it was read is not under this lock; the
				// next pass finds it with its new board.
				var isOnBoard bool
				err := tx.QueryRow(ctx, `SELECT board_id = $2 FROM cards WHERE id = $1`, card.ID, card.BoardID).Scan(&isOnBoard)
				if err != nil || !isOnBoard {
					return err
				}
				return refreshCardLinks(ctx, tx, card.ID)
			})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				log.Error().Err(err).Str("card", card.ID).Msg("work out link addresses")
				return false
			}
		}
	}
}
