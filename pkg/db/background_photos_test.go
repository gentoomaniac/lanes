package db_test

import (
	"context"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var backgroundPhotosMigration = migrationVersion("background_photos")

// TestBackgroundPhotosMigrationMovesBoardPhotosToTheOwnersLibrary seeds the board photos of the
// release before the library (card-less attachments), migrates and checks that every background
// keeps working and the card files stay, then rolls back and checks that every board gets its photo
// back.
func TestBackgroundPhotosMigrationMovesBoardPhotosToTheOwnersLibrary(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, backgroundPhotosMigration-1); err != nil {
		t.Fatal(err)
	}

	var ada, team string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`).Scan(&ada); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	var personal, teamBoard, list, card, personalPhoto, teamPhoto string
	err := pool.QueryRow(ctx, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('Mine', $1, $1) RETURNING id`, ada).Scan(&personal)
	if err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO boards (title, owner_team_id, created_by) VALUES ('Ours', $1, $2) RETURNING id`, team, ada).Scan(&teamBoard)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Todo', 1) RETURNING id`, personal).Scan(&list); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO cards (list_id, board_id, title, position, created_by) VALUES ($1, $2, 'Card', 1, $3) RETURNING id`, list, personal, ada).Scan(&card); err != nil {
		t.Fatal(err)
	}
	insertAttachment := func(boardID string, cardID *string, key string) string {
		var id string
		err := pool.QueryRow(ctx,
			`INSERT INTO attachments (board_id, card_id, filename, content_type, size_bytes, storage_key, uploaded_by)
			 VALUES ($1, $2, 'f.png', 'image/png', 10, $3, $4) RETURNING id`, boardID, cardID, key, ada).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	personalPhoto = insertAttachment(personal, nil, "key-personal")
	teamPhoto = insertAttachment(teamBoard, nil, "key-team")
	insertAttachment(personal, &card, "key-card")
	mustExec(t, pool, `UPDATE boards SET background = 'image:' || $2 WHERE id = $1`, personal, personalPhoto)
	mustExec(t, pool, `UPDATE boards SET background = 'image:' || $2 WHERE id = $1`, teamBoard, teamPhoto)

	if err := db.MigrateTo(ctx, pool, backgroundPhotosMigration); err != nil {
		t.Fatal(err)
	}
	var count int
	for name, tc := range map[string]struct{ photo, ownerColumn, owner string }{
		"personal": {personalPhoto, "owner_user_id", ada},
		"team":     {teamPhoto, "owner_team_id", team},
	} {
		err := pool.QueryRow(ctx, `SELECT count(*) FROM background_photos WHERE id = $1 AND `+tc.ownerColumn+` = $2`, tc.photo, tc.owner).Scan(&count)
		if err != nil || count != 1 {
			t.Errorf("%s photo in the owner's library: %d, %v", name, count, err)
		}
	}
	if got := mustScan(t, pool, `SELECT (SELECT count(*) FROM attachments), (SELECT count(*) FROM boards b JOIN background_photos p ON b.background = 'image:' || p.id::text), 0`); got[0] != int64(1) || got[1] != int64(2) {
		t.Errorf("attachments left and boards whose photo is in a library: %v", got[:2])
	}

	if err := db.RollbackTo(ctx, pool, backgroundPhotosMigration-1); err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx,
		`SELECT count(*) FROM boards b JOIN attachments a ON b.background = 'image:' || a.id::text AND a.board_id = b.id AND a.card_id IS NULL`).Scan(&count)
	if err != nil || count != 2 {
		t.Errorf("boards that have their photo as an attachment again: %d, %v", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM attachments`).Scan(&count); err != nil || count != 3 {
		t.Errorf("attachments after the rollback: %d, %v (two photos and the card file)", count, err)
	}
	var isGone bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('background_photos') IS NULL`).Scan(&isGone); err != nil || !isGone {
		t.Errorf("the library table after the rollback: gone %v, %v", isGone, err)
	}
}
