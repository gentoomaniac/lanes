package api

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/budgets"
)

// checkTitle and checkText answer 400 for a value longer than the limits of pkg/budgets. The
// request body cap (1 MiB) bounds the work of counting.
func checkTitle(field, value string) error { return checkLength(field, value, budgets.TitleChars) }
func checkText(field, value string) error  { return checkLength(field, value, budgets.TextChars) }

func checkLength(field, value string, maxChars int) error {
	if utf8.RuneCountInString(value) > maxChars {
		return badRequest(fmt.Sprintf("%s must have at most %d characters", field, maxChars))
	}
	return nil
}

// checkOptionalTitle and checkOptionalText are for the fields of PATCH requests.
func checkOptionalTitle(field string, value *string) error {
	if value == nil {
		return nil
	}
	return checkTitle(field, *value)
}

func checkOptionalText(field string, value *string) error {
	if value == nil {
		return nil
	}
	return checkText(field, *value)
}

// requireRoom answers 400 when the query, which counts the existing parts (what) for its
// arguments, has reached budget. Callers hold the board lock, so that concurrent creates cannot
// both take the last place.
func requireRoom(ctx context.Context, tx pgx.Tx, what string, budget int, countSQL string, args ...any) error {
	var existing int
	if err := tx.QueryRow(ctx, countSQL, args...).Scan(&existing); err != nil {
		return err
	}
	if existing >= budget {
		return badRequest(fmt.Sprintf("at most %d %s are allowed here", budget, what))
	}
	return nil
}
