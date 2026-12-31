package api

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Labels belong to a board, so a card that moves to another board gets the target's labels that
// stand for its own. The match is by name and made once, in memory, before anything is deleted
// (see "Moving cards between boards" in docs/design.md); the dialog's preview is the same
// function in TypeScript (web/src/board/card/labelMatching.ts), and both are tested against
// testdata/label_matching.json.

const (
	droppedNoMatch   = "no match"
	droppedOverLimit = "over the label limit"
)

// droppedLabel is a label of the card that the move did not take along, and why.
type droppedLabel struct {
	Name   string `json:"name"`
	Color  string `json:"color"`
	Reason string `json:"reason"`
}

// labelMapping is what matchLabels decides: the target labels the card gets, in the order of the
// source labels (colour, id), by name (the colour for a label with no name) for the history, and
// the source labels it does not take along.
type labelMapping struct {
	Keep    []string       `json:"keep"`
	Carried []string       `json:"carried"`
	Dropped []droppedLabel `json:"dropped"`
}

// labelKey is what two labels must share to stand for each other: the name without case and
// surrounding space, or for a label with no name its colour. The two kinds never match each
// other (a label named "red" is not a red label with no name).
func labelKey(l label) string {
	if name := strings.ToLower(strings.TrimSpace(l.Name)); name != "" {
		return "name:" + name
	}
	return "colour:" + l.Color
}

// matchLabels maps the labels of a card, which the caller passes in (colour, id) order, to the
// labels of the target board. The target label of a source label is the one with its key, the
// same colour first, then the smallest id. Two source labels may share a target label, which the
// card then has once. At most limit labels are kept, the first in order; the rest are dropped as
// over the limit, those with no target as no match.
func matchLabels(source, target []label, limit int) labelMapping {
	byKey := map[string][]label{}
	for _, t := range target {
		byKey[labelKey(t)] = append(byKey[labelKey(t)], t)
	}
	mapping := labelMapping{Keep: []string{}, Carried: []string{}, Dropped: []droppedLabel{}}
	for _, s := range source {
		candidates := byKey[labelKey(s)]
		if len(candidates) == 0 {
			mapping.Dropped = append(mapping.Dropped, droppedLabel{Name: s.Name, Color: s.Color, Reason: droppedNoMatch})
			continue
		}
		pool := candidates
		if sameColour := slices.DeleteFunc(slices.Clone(candidates), func(t label) bool { return t.Color != s.Color }); len(sameColour) > 0 {
			pool = sameColour
		}
		best := slices.MinFunc(pool, func(a, b label) int { return strings.Compare(a.ID, b.ID) })
		if slices.Contains(mapping.Keep, best.ID) {
			continue
		}
		if len(mapping.Keep) >= limit {
			mapping.Dropped = append(mapping.Dropped, droppedLabel{Name: s.Name, Color: s.Color, Reason: droppedOverLimit})
			continue
		}
		mapping.Keep = append(mapping.Keep, best.ID)
		carried := best.Name
		if strings.TrimSpace(carried) == "" {
			carried = best.Color
		}
		mapping.Carried = append(mapping.Carried, carried)
	}
	return mapping
}

// mapCardLabels reads the labels of the card and of the target board and decides what the card
// keeps. It changes nothing: the caller replaces the card's labels with mapping.Keep.
func mapCardLabels(ctx context.Context, tx pgx.Tx, cardID, targetBoardID string, limit int) (labelMapping, error) {
	read := func(query string, args ...any) ([]label, error) {
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[label])
	}
	source, err := read(`SELECT l.id, l.name, l.color FROM card_labels cl JOIN labels l ON l.id = cl.label_id WHERE cl.card_id = $1 ORDER BY l.color, l.id`, cardID)
	if err != nil {
		return labelMapping{}, err
	}
	target, err := read(`SELECT id, name, color FROM labels WHERE board_id = $1 ORDER BY id`, targetBoardID)
	if err != nil {
		return labelMapping{}, err
	}
	return matchLabels(source, target, limit), nil
}
