package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// maxStorageLimitMB bounds the quota settings; the column is an integer.
const maxStorageLimitMB = 100_000_000

// uploadedBytesSQL is a SQL expression for the bytes the user (the users row of the query,
// aliased by prefix) uploaded: attachments, chat files and background photos. Avatars have a fixed small
// size and link preview pictures are fetched by the server, so neither counts.
func uploadedBytesSQL(prefix string) string {
	return `(SELECT coalesce(sum(size_bytes), 0) FROM attachments WHERE uploaded_by = ` + prefix + `id)
	      + (SELECT coalesce(sum(size_bytes), 0) FROM chat_files WHERE uploaded_by = ` + prefix + `id)
	      + (SELECT coalesce(sum(size_bytes), 0) FROM background_photos WHERE uploaded_by = ` + prefix + `id)`
}

// defaultStorageLimitMB is the server-wide quota until one is stored: none.
const defaultStorageLimitMB = 0

// storageLimitMB is the quota of the user in MiB, 0 for none: their own override, or the server
// setting. A bot has its own row and so its own usage and override, with the same server default.
func storageLimitMB(ctx context.Context, q querier, userID string) (int, error) {
	var override *int
	if err := q.QueryRow(ctx, `SELECT storage_limit_mb FROM users WHERE id = $1`, userID).Scan(&override); err != nil {
		return 0, err
	}
	if override != nil {
		return *override, nil
	}
	return getSetting(ctx, q, settingStorageLimitMB, defaultStorageLimitMB)
}

// storageUsage returns the bytes the user uploaded and their quota in MiB (0 for none).
func storageUsage(ctx context.Context, q querier, userID string) (usedBytes int64, limitMB int, err error) {
	if err := q.QueryRow(ctx, `SELECT `+uploadedBytesSQL("users.")+` FROM users WHERE id = $1`, userID).Scan(&usedBytes); err != nil {
		return 0, 0, err
	}
	limitMB, err = storageLimitMB(ctx, q, userID)
	return usedBytes, limitMB, err
}

// requireStorageFor fails with 403 when storing newBytes more would take the user over their
// quota. It is only atomic in a transaction that holds the user's row FOR NO KEY UPDATE (planned in
// txPlan.Users), which makes the uploads of one user take turns.
func requireStorageFor(ctx context.Context, tx pgx.Tx, userID string, newBytes int64) error {
	usedBytes, limitMB, err := storageUsage(ctx, tx, userID)
	if err != nil {
		return err
	}
	if limitMB > 0 && usedBytes+newBytes > int64(limitMB)<<20 {
		return newError(http.StatusForbidden, fmt.Sprintf("Your storage limit of %d MiB is used up; delete files or ask an admin", limitMB))
	}
	return nil
}

// optionalLimit is a JSON field that may be absent (leave as is), null (follow the server
// setting) or a number of MiB (0 is unlimited).
type optionalLimit struct {
	isSet bool
	value *int
}

func (l *optionalLimit) UnmarshalJSON(data []byte) error {
	l.isSet = true
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	l.value = new(int)
	return json.Unmarshal(data, l.value)
}

func (l optionalLimit) validate() error {
	if l.value != nil && (*l.value < 0 || *l.value > maxStorageLimitMB) {
		return badRequest(fmt.Sprintf("storage_limit_mb must be null or between 0 and %d", maxStorageLimitMB))
	}
	return nil
}
