package api

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/linkpreview"
)

// startLinkPreviewWorkers runs the workers that fetch queued addresses and the sweep, until ctx ends.
func (s *Server) startLinkPreviewWorkers(ctx context.Context) {
	for range linkPreviewWorkers {
		s.workers.start("link preview fetch", func() {
			for {
				select {
				case <-ctx.Done():
					return
				case job := <-s.previews.queue:
					s.previews.start(job)
					s.fetchLinkPreview(ctx, job)
					s.previews.finish(job)
				}
			}
		})
	}
	s.workers.start("link preview sweep", func() {
		for {
			s.sweepLinkPreviews(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(linkPreviewSweepInterval):
			case <-s.previews.sweepNow:
			}
		}
	})
}

// errPreviewNotWanted ends the transaction that would store a preview no live card links to
// any more.
var errPreviewNotWanted = errors.New("no live card of the board links to the address")

// isPreviewWanted tells whether a live card of the board still has the address, so that a job
// whose address was dismissed or removed since it was queued is dropped.
func isPreviewWanted(ctx context.Context, db querier, job previewJob) (bool, error) {
	var isWanted bool
	err := db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM cards c WHERE c.board_id = $1 AND c.link_urls @> ARRAY[$2]::text[] AND `+liveCardSQL+`)`,
		job.BoardID, job.URL).Scan(&isWanted)
	return isWanted, err
}

// isPreviewFresh tells whether the address has a stored preview, or failure entry, that has not
// expired.
func isPreviewFresh(ctx context.Context, db querier, job previewJob) (bool, error) {
	var isFresh bool
	err := db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM link_previews WHERE board_id = $1 AND url = $2 AND expires_at > now())`,
		job.BoardID, job.URL).Scan(&isFresh)
	return isFresh, err
}

// fetchLinkPreview fetches one page and caches the result, a failure as well (for a shorter time).
func (s *Server) fetchLinkPreview(ctx context.Context, job previewJob) {
	if enabled, err := linkPreviewsEnabled(ctx, s.db); err != nil || !enabled {
		return
	}
	if wanted, err := isPreviewWanted(ctx, s.db, job); err != nil || !wanted {
		return
	}
	// A request that came in during an earlier fetch of the address runs again afterwards and
	// finds the result stored.
	if isFresh, err := isPreviewFresh(ctx, s.db, job); err != nil || isFresh {
		return
	}
	// Over the quota of its board the job is dropped: waiting would hold a worker, and the
	// sweep queues it again later.
	if !s.previews.boardLimit.allow(job.BoardID, 1) || !s.previews.waitForInstanceSlot(ctx) {
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, linkPreviewFetchTimeout)
	defer cancel()
	preview, err := s.previews.fetcher.Fetch(fetchCtx, job.URL)
	s.metrics.jobRan("link preview fetch", resultOf(err))
	if err != nil {
		s.recordFailedLinkPreview(ctx, job, err)
		return
	}

	maxImageKB, err := readSetting[int](ctx, s, s.db, settingLinkPreviewImageMaxKB)
	if err != nil {
		log.Error().Err(err).Msg("read the link preview picture size")
		return
	}
	imageKey, imageSize := s.storePreviewImage(ctx, preview.Image, int64(maxImageKB)<<10)
	faviconKey, faviconSize := s.storePreviewImage(ctx, preview.Favicon, int64(maxImageKB)<<10)
	var oldImageKey, oldFaviconKey *string
	// The row and the event are one transaction: the viewers hear of the preview exactly when it
	// is stored. The old files go after the commit, the new ones if it fails.
	// The shared board lock makes a dismissal that is committing finish first, so the check below
	// sees it.
	err = s.inTxPlanned(ctx, txPlan{SharedBoards: []string{job.BoardID}}, func(tx pgx.Tx) error {
		oldImageKey, oldFaviconKey = nil, nil
		if isWanted, err := isPreviewWanted(ctx, tx, job); err != nil || !isWanted {
			return cmp.Or(err, errPreviewNotWanted)
		}
		err := tx.QueryRow(ctx, `SELECT image_key, favicon_key FROM link_previews WHERE board_id = $1 AND url = $2`, job.BoardID, job.URL).
			Scan(&oldImageKey, &oldFaviconKey)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO link_previews (board_id, url, expires_at, title, description, site_name, image_key, favicon_key, size_bytes)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			 ON CONFLICT (board_id, url) DO UPDATE SET fetched_at = now(), last_used_at = now(), expires_at = $3, error = NULL,
			   title = $4, description = $5, site_name = $6, image_key = $7, favicon_key = $8, size_bytes = $9`,
			job.BoardID, job.URL, time.Now().Add(linkPreviewTTL), preview.Title, preview.Description, preview.SiteName,
			imageKey, faviconKey, imageSize+faviconSize)
		if err != nil {
			return err
		}
		// One event for the board: its viewers refetch the board, and an open card with it.
		return emitBoardEvent(ctx, tx, "", event{BoardID: job.BoardID, Type: eventBoardUpdated})
	})
	if err != nil {
		if !errors.Is(err, errPreviewNotWanted) {
			log.Error().Err(err).Str("host", hostOf(job.URL)).Msg("store link preview")
		}
		s.removeFiles(ctx, nonEmpty([]string{deref(imageKey), deref(faviconKey)}))
		return
	}
	s.removeFiles(ctx, nonEmpty([]string{deref(oldImageKey), deref(oldFaviconKey)}))
	s.evictLinkPreviews(ctx)
}

// recordFailedLinkPreview stores the failure entry of a page. It clears what an earlier fetch
// found, so that retries cannot keep old content alive; the entry itself stops new fetches for
// a day. If a preview was showing, the viewers hear of it going away in the same transaction.
func (s *Server) recordFailedLinkPreview(ctx context.Context, job previewJob, fetchErr error) {
	var imageKey, faviconKey string
	var wasShowing bool
	// Like a stored result, a failure is only recorded for an address a live card still has.
	err := s.inTxPlanned(ctx, txPlan{SharedBoards: []string{job.BoardID}}, func(tx pgx.Tx) error {
		if isWanted, err := isPreviewWanted(ctx, tx, job); err != nil || !isWanted {
			return cmp.Or(err, errPreviewNotWanted)
		}
		err := tx.QueryRow(ctx,
			`INSERT INTO link_previews AS p (board_id, url, expires_at, error) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (board_id, url) DO UPDATE SET fetched_at = now(), expires_at = $3, error = $4,
			   title = '', description = '', site_name = '', image_key = NULL, favicon_key = NULL, size_bytes = 0
			 RETURNING coalesce((SELECT o.image_key FROM link_previews o WHERE o.board_id = $1 AND o.url = $2), ''),
			           coalesce((SELECT o.favicon_key FROM link_previews o WHERE o.board_id = $1 AND o.url = $2), ''),
			           coalesce((SELECT o.error IS NULL FROM link_previews o WHERE o.board_id = $1 AND o.url = $2), false)`,
			job.BoardID, job.URL, time.Now().Add(linkPreviewFailureTTL), clipText(fetchErr.Error(), 300)).Scan(&imageKey, &faviconKey, &wasShowing)
		if err != nil || !wasShowing {
			return err
		}
		return emitBoardEvent(ctx, tx, "", event{BoardID: job.BoardID, Type: eventBoardUpdated})
	})
	if errors.Is(err, errPreviewNotWanted) {
		return
	}
	if err != nil {
		log.Error().Err(err).Str("host", hostOf(job.URL)).Msg("record failed link preview")
		return
	}
	s.removeFiles(ctx, nonEmpty([]string{imageKey, faviconKey}))
}

// storePreviewImage puts a downloaded picture in the file store and returns its key and size, or
// nil. A picture over maxBytes is left out, not shrunk: the fetcher already re-encodes it to
// the size it wants, and a smaller one would need a second encoding pass for little gain.
func (s *Server) storePreviewImage(ctx context.Context, image *linkpreview.Image, maxBytes int64) (*string, int64) {
	if image == nil || int64(len(image.Data)) > maxBytes {
		return nil, 0
	}
	stored, err := s.store.Put(ctx, bytes.NewReader(image.Data), maxStoredPreviewImage, image.ContentType)
	if err != nil {
		log.Error().Err(err).Msg("store link preview image")
		return nil, 0
	}
	return &stored.Key, stored.Size
}

// evictLinkPreviews deletes the least recently used entries with pictures while the cache holds
// more than the size setting allows.
func (s *Server) evictLinkPreviews(ctx context.Context) {
	limitMB, err := readSetting[int](ctx, s, s.db, settingLinkPreviewCacheMB)
	if err != nil {
		log.Error().Err(err).Msg("read the link preview cache size")
		return
	}
	var total int64
	if err := s.db.QueryRow(ctx, `SELECT coalesce(sum(size_bytes), 0) FROM link_previews`).Scan(&total); err != nil {
		log.Error().Err(err).Msg("measure the link preview cache")
		return
	}
	for total > int64(limitMB)<<20 {
		rows, err := s.db.Query(ctx,
			`SELECT board_id, url, size_bytes FROM link_previews WHERE size_bytes > 0 ORDER BY last_used_at LIMIT $1`, evictionBatch)
		if err != nil {
			log.Error().Err(err).Msg("evict link previews")
			return
		}
		candidates, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
			BoardID, URL string
			Size         int64
		}])
		if err != nil || len(candidates) == 0 {
			return
		}
		for _, candidate := range candidates {
			if total <= int64(limitMB)<<20 {
				return
			}
			var imageKey, faviconKey string
			err := s.db.QueryRow(ctx,
				`DELETE FROM link_previews WHERE board_id = $1 AND url = $2
				 RETURNING coalesce(image_key, ''), coalesce(favicon_key, '')`, candidate.BoardID, candidate.URL).Scan(&imageKey, &faviconKey)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				log.Error().Err(err).Msg("evict a link preview")
				return
			}
			total -= candidate.Size
			s.removeFiles(ctx, nonEmpty([]string{imageKey, faviconKey}))
		}
	}
}
