package api

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

const (
	notificationJobInterval = 5 * time.Minute

	// NotificationJobsLockID is the key of the advisory lock that lets one server process at a
	// time run the jobs, however many are connected to the database.
	NotificationJobsLockID = 7_368_202
)

const (
	dueSoonBatchCards = 1000
	cleanupBatchRows  = 10000
	// jobRunTimeout ends a run that has too much to do; the next run goes on where it stopped.
	jobRunTimeout = 30 * time.Second
	// batchTimeout bounds one statement, so that a slow batch cannot hold locks for long.
	batchTimeout = "10s"
)

// dueCandidatesSQL picks up to dueSoonBatchCards cards that are due within 24 hours and were
// not reminded of that due date yet.
var dueCandidatesSQL = `
	SELECT c.id, c.board_id
	FROM cards c JOIN lists l ON l.id = c.list_id JOIN boards b ON b.id = c.board_id
	WHERE c.due_at BETWEEN now() AND now() + interval '24 hours'
	  AND NOT c.due_complete AND NOT c.archived AND NOT l.archived AND NOT b.archived
	  AND NOT EXISTS (SELECT 1 FROM due_reminders r WHERE r.card_id = c.id AND r.due_at = c.due_at)
	ORDER BY c.due_at, c.id
	LIMIT ` + strconv.Itoa(dueSoonBatchCards)

// dueSoonSQL notifies the members of the cards in $1, once per card and due date:
// due_reminders holds every (card, due date) that was reminded, so a due date that comes back
// (A, B, A) is not reminded twice. The reminder is an activity row without an actor, so every
// member is a recipient who can still read the board. The conditions are checked again, as the
// cards may have changed since they were picked.
var dueSoonSQL = `
	WITH candidates AS (
	  SELECT c.id, c.due_at
	  FROM cards c JOIN lists l ON l.id = c.list_id JOIN boards b ON b.id = c.board_id
	  WHERE c.id = ANY($1::uuid[]) AND c.due_at BETWEEN now() AND now() + interval '24 hours'
	    AND NOT c.due_complete AND NOT c.archived AND NOT l.archived AND NOT b.archived
	), due AS (
	  INSERT INTO due_reminders (card_id, due_at) SELECT id, due_at FROM candidates
	  ON CONFLICT DO NOTHING
	  RETURNING card_id, due_at
	), a AS (
	  INSERT INTO activity (board_id, card_id, kind, data)
	  SELECT c.board_id, d.card_id, 'card_due_soon', jsonb_build_object('due_at', d.due_at)
	  FROM due d JOIN cards c ON c.id = d.card_id
	  RETURNING id, board_id, team_id, card_id, chat_message_id, user_id
	), inserted AS (
	  INSERT INTO notifications (user_id, activity_id)
	  SELECT cm.user_id, a.id FROM a JOIN card_members cm ON cm.card_id = a.card_id
	  WHERE ` + canReadSQL("cm.user_id") + `
	  RETURNING id, user_id
	)
	` + notifyOnCommitSQL

// The cleanup statements delete a batch of notifications older than 90 days, and of reminders
// whose due date is long past (they cannot match the 24 hour window any more). Each returns
// its row count.
var (
	cleanupNotificationsSQL = `WITH gone AS (
	  DELETE FROM notifications WHERE id IN (
	    SELECT id FROM notifications WHERE created_at < now() - interval '90 days' LIMIT ` + strconv.Itoa(cleanupBatchRows) + `)
	  RETURNING 1) SELECT count(*) FROM gone`
	cleanupRemindersSQL = `WITH gone AS (
	  DELETE FROM due_reminders WHERE (card_id, due_at) IN (
	    SELECT card_id, due_at FROM due_reminders WHERE due_at < now() - interval '1 day' LIMIT ` + strconv.Itoa(cleanupBatchRows) + `)
	  RETURNING 1) SELECT count(*) FROM gone`
)

// RunNotificationJobs creates the due-soon notifications and deletes old notifications, in
// bounded batches of their own transactions, for at most jobRunTimeout. It does nothing when
// another process holds the lock, so it is safe to call from every server process.
func RunNotificationJobs(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, jobRunTimeout)
	defer cancel()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// A session lock, as the run spans several transactions.
	var isLocked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, NotificationJobsLockID).Scan(&isLocked); err != nil || !isLocked {
		return err
	}
	defer func() {
		unlockCtx, cancelUnlock := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancelUnlock()
		if _, err := conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, NotificationJobsLockID); err != nil {
			// The connection is unusable; do not put it back with the lock held.
			conn.Hijack().Close(unlockCtx) //nolint:errcheck // being discarded
		}
	}()
	jobs := []struct {
		batch     func(ctx context.Context, tx pgx.Tx) (handled int64, err error)
		batchSize int64
	}{
		{notifyDueSoonBatch, dueSoonBatchCards},
		{countingBatch(cleanupNotificationsSQL), cleanupBatchRows},
		{countingBatch(cleanupRemindersSQL), cleanupBatchRows},
	}
	for _, job := range jobs {
		for {
			handled, err := runBatch(ctx, conn, job.batch)
			if isDeadlock(err) {
				// Another transaction won; the next run picks the work up again.
				log.Warn().Err(err).Msg("notification jobs hit a deadlock")
				return nil
			}
			if err != nil {
				return err
			}
			if handled < job.batchSize {
				break
			}
		}
	}
	return nil
}

// countingBatch is a batch of one statement that returns the number of rows it handled.
func countingBatch(sql string) func(ctx context.Context, tx pgx.Tx) (int64, error) {
	return func(ctx context.Context, tx pgx.Tx) (int64, error) {
		var handled int64
		err := tx.QueryRow(ctx, sql).Scan(&handled)
		return handled, err
	}
}

func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

// notifyDueSoonBatch picks the cards, locks their boards and then the cards (both in id order,
// FOR KEY SHARE: the foreign keys of what follows would take these locks anyway, in the other
// order, and board deletion locks the board before its cards), and reminds. Cards whose board
// vanished in between are skipped.
func notifyDueSoonBatch(ctx context.Context, tx pgx.Tx) (handled int64, err error) {
	rows, err := tx.Query(ctx, dueCandidatesSQL)
	if err != nil {
		return 0, err
	}
	var cardIDs, boardIDs []string
	for rows.Next() {
		var cardID, boardID string
		if err := rows.Scan(&cardID, &boardID); err != nil {
			return 0, err
		}
		cardIDs, boardIDs = append(cardIDs, cardID), append(boardIDs, boardID)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(cardIDs) == 0 {
		return 0, nil
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM boards WHERE id = ANY($1::uuid[]) ORDER BY id FOR KEY SHARE`, boardIDs); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM cards WHERE id = ANY($1::uuid[]) ORDER BY id FOR KEY SHARE`, cardIDs); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, dueSoonSQL, cardIDs); err != nil {
		return 0, err
	}
	return int64(len(cardIDs)), nil
}

// runBatch runs one batch in its own transaction with a statement timeout; it returns the
// number of rows the batch handled.
func runBatch(ctx context.Context, conn *pgxpool.Conn, batch func(ctx context.Context, tx pgx.Tx) (int64, error)) (int64, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+batchTimeout+`'`); err != nil {
		return 0, err
	}
	handled, err := batch(ctx, tx)
	if err != nil {
		return 0, err
	}
	return handled, tx.Commit(ctx)
}

// runNotificationJobs runs the jobs now and then every notificationJobInterval until ctx ends.
func runNotificationJobs(ctx context.Context, pool *pgxpool.Pool) {
	ticker := time.NewTicker(notificationJobInterval)
	defer ticker.Stop()
	for {
		if err := RunNotificationJobs(ctx, pool); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("run notification jobs")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
