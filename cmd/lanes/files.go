package main

import (
	"context"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/orphans"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// runFiles prints the files that no database row refers to and the rows whose file is gone; with
// deleteOrphans it also removes the files. Database rows are never changed.
func runFiles(ctx context.Context, out io.Writer, pool *pgxpool.Pool, store *storage.Filesystem, deleteOrphans bool) error {
	report, err := orphans.Check(ctx, pool, store)
	if err != nil {
		return err
	}

	var orphanBytes int64
	for _, file := range report.Orphans {
		orphanBytes += file.Size
		fmt.Fprintf(out, "orphan file: %s (%d bytes)\n", file.Path, file.Size)
	}
	for _, missing := range report.Missing {
		fmt.Fprintf(out, "missing file: %s refers to %s\n", missing.Row, missing.Key)
	}
	fmt.Fprintf(out, "%d orphan files (%d bytes), %d rows refer to a missing file\n",
		len(report.Orphans), orphanBytes, len(report.Missing))

	if !deleteOrphans {
		if len(report.Orphans) > 0 {
			fmt.Fprintln(out, "nothing deleted; run again with --delete to remove the orphan files")
		}
		return nil
	}
	freed, err := report.Delete()
	fmt.Fprintf(out, "deleted orphan files, freed %d bytes\n", freed)
	return err
}
