// Package orphans compares the file store with the database: files nothing refers to, and rows
// that refer to files that are gone. It is for the offline "lanes files" command; a running
// server may have stored a file that its request has not recorded yet, which would look like an
// orphan.
package orphans

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/storage"
)

// references lists every database column that holds a file store key. A query returns the row's
// description and its key; NULL and empty keys are left out.
var references = []struct {
	name  string
	query string
}{
	{"attachment", `SELECT 'attachment ' || id, storage_key FROM attachments WHERE storage_key IS NOT NULL`},
	{"chat file", `SELECT 'chat file ' || id, storage_key FROM chat_files WHERE storage_key IS NOT NULL`},
	{"board background photo", `SELECT 'background photo ' || id, storage_key FROM background_photos`},
	{"avatar", `SELECT 'avatar of user ' || id, avatar_key FROM users WHERE avatar_key IS NOT NULL`},
	{"link preview picture", `SELECT 'link preview picture of board ' || board_id || ' ' || url, image_key FROM link_previews WHERE image_key IS NOT NULL`},
	{"link preview icon", `SELECT 'link preview icon of board ' || board_id || ' ' || url, favicon_key FROM link_previews WHERE favicon_key IS NOT NULL`},
	// Files a running Trello import has stored but no board has taken over yet.
	{"staged import file", `SELECT 'staged file of import ' || id, unnest(staged_keys) FROM trello_imports`},
}

// MissingFile is a database row whose file is not in the store.
type MissingFile struct {
	Row string
	Key string
}

// Report is the difference between the store and the database.
type Report struct {
	// Orphans are files in the store that no row refers to.
	Orphans []storage.Listed
	// Missing are rows whose file is not in the store.
	Missing []MissingFile
}

// Check compares the files of the store with the keys in the database.
func Check(ctx context.Context, pool *pgxpool.Pool, store *storage.Filesystem) (Report, error) {
	files, err := store.List()
	if err != nil {
		return Report{}, fmt.Errorf("list the file store: %w", err)
	}
	onDisk := make(map[string]bool, len(files))
	for _, file := range files {
		if file.Key != "" {
			onDisk[file.Key] = true
		}
	}

	var report Report
	referenced := map[string]bool{}
	for _, reference := range references {
		rows, err := pool.Query(ctx, reference.query)
		if err != nil {
			return Report{}, fmt.Errorf("read %s keys: %w", reference.name, err)
		}
		for rows.Next() {
			var row, key string
			if err := rows.Scan(&row, &key); err != nil {
				rows.Close()
				return Report{}, err
			}
			referenced[key] = true
			if !onDisk[key] {
				report.Missing = append(report.Missing, MissingFile{Row: row, Key: key})
			}
		}
		if err := rows.Err(); err != nil {
			return Report{}, fmt.Errorf("read %s keys: %w", reference.name, err)
		}
	}

	for _, file := range files {
		if !referenced[file.Key] {
			report.Orphans = append(report.Orphans, file)
		}
	}
	return report, nil
}

// Delete removes the orphan files of a report and returns how many bytes that freed. It
// continues past a file it cannot remove and reports the first such error.
func (r Report) Delete() (freed int64, err error) {
	for _, file := range r.Orphans {
		if removeErr := os.Remove(file.Path); removeErr != nil {
			if err == nil {
				err = removeErr
			}
			continue
		}
		freed += file.Size
	}
	return freed, err
}
