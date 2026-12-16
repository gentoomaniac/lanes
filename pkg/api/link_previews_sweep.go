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
	if enabled, err := linkPreviewsEnabled(ctx, s.db); err != nil || !enabled {
		return
	}
	const liveCard = `EXISTS (SELECT 1 FROM boards b WHERE b.id = c.board_id AND NOT b.archived) AND NOT c.archived`
	s.queueJobs(ctx,
		`SELECT DISTINCT c.board_id, u.url FROM cards c CROSS JOIN LATERAL unnest(c.link_urls) AS u(url)
		 LEFT JOIN link_previews p ON p.board_id = c.board_id AND p.url = u.url
		 WHERE p.url IS NULL AND `+liveCard+` LIMIT `+strconv.Itoa(linkPreviewSweepBatch))
	// The index on expires_at finds the expired ones.
	s.queueJobs(ctx,
		`SELECT p.board_id, p.url FROM link_previews p WHERE p.expires_at < now()
		   AND EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url] AND `+liveCard+`)
		 ORDER BY p.expires_at LIMIT `+strconv.Itoa(linkPreviewSweepBatch))

	rows, err := s.db.Query(ctx,
		`DELETE FROM link_previews p WHERE p.fetched_at < $1
		   AND NOT EXISTS (SELECT 1 FROM cards c WHERE c.board_id = p.board_id AND c.link_urls @> ARRAY[p.url])
		 RETURNING coalesce(p.image_key, ''), coalesce(p.favicon_key, '')`, time.Now().Add(-unusedPreviewGrace))
	if err != nil {
		log.Error().Err(err).Msg("delete unused link previews")
		return
	}
	var keys []string
	for rows.Next() {
		var imageKey, faviconKey string
		if err := rows.Scan(&imageKey, &faviconKey); err == nil {
			keys = append(keys, imageKey, faviconKey)
		}
	}
	rows.Close()
	s.removeFiles(ctx, nonEmpty(keys))
}

// workOutCardLinks fills link_urls of the cards that have none yet. It returns false when the
// database failed; a card deleted meanwhile is skipped.
func (s *Server) workOutCardLinks(ctx context.Context) bool {
	for {
		rows, err := s.db.Query(ctx, `SELECT id FROM cards WHERE link_urls IS NULL LIMIT $1`, linkPreviewSweepBatch)
		if err != nil {
			log.Error().Err(err).Msg("find cards without link addresses")
			return false
		}
		cardIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(cardIDs) == 0 {
			return err == nil
		}
		for _, cardID := range cardIDs {
			err := s.inTx(ctx, func(tx pgx.Tx) error { return refreshCardLinks(ctx, tx, cardID) })
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				log.Error().Err(err).Str("card", cardID).Msg("work out link addresses")
				return false
			}
		}
	}
}
