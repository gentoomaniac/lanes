package orphans

import (
	"regexp"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestMain(m *testing.M) { dbtest.Run(m) }

// notFileKeys are columns named like a key that hold something else.
var notFileKeys = map[string]string{}

// A column with file keys that `references` misses makes `lanes files --delete` remove live files,
// so a new one has to be added there (or to notFileKeys).
func TestEveryFileKeyColumnIsReferenced(t *testing.T) {
	pool := dbtest.New(t)
	rows, err := pool.Query(t.Context(), `
		SELECT c.table_name, c.column_name
		FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		  AND (c.column_name LIKE '%\_key' OR c.column_name LIKE '%\_keys')
		ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	found := 0
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		found++
		qualified := table + "." + column
		if _, ok := notFileKeys[qualified]; ok {
			continue
		}
		referenced := false
		for _, reference := range references {
			if strings.Contains(reference.query, column) && regexp.MustCompile(`\bFROM `+table+`\b`).MatchString(reference.query) {
				referenced = true
			}
		}
		if !referenced {
			t.Errorf("%s looks like a file store key but no entry of references reads it; add one, or list it in notFileKeys with the reason", qualified)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("found no key columns at all: the query is broken")
	}
}
