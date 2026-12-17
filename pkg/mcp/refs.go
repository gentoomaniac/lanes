package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Boards are also named by their slug (LT) and cards by their reference (LT-42); the API
// resolves both for the boards the token's user is a member of, see "Card numbers and board
// slugs" in docs/design.md.

var (
	slugPattern      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,9}$`)
	cardRefPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{1,9}-[0-9]{1,9}$`)
	textRefPattern   = regexp.MustCompile(`#([A-Za-z][A-Za-z0-9]{1,9}-[0-9]{1,9})\b`)
	errUnknownTarget = errors.New("nothing is named so")
)

// apiRefTarget is what GET /api/refs/{ref} answers.
type apiRefTarget struct {
	BoardID string `json:"board_id"`
	Card    *struct {
		ID string `json:"id"`
	} `json:"card"`
}

// lookupRef asks the API what a slug or card reference leads to; errUnknownTarget when nothing
// does, which the API answers the same way for boards the user may not see.
func (c *Client) lookupRef(ctx context.Context, ref string) (apiRefTarget, error) {
	var target apiRefTarget
	err := c.get(ctx, "/api/refs/"+ref, nil, &target)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return apiRefTarget{}, errUnknownTarget
	}
	return target, err
}

// findCardByRef returns the id of the card a reference like LT-42 names, and false when it
// names none the user may know.
func (c *Client) findCardByRef(ctx context.Context, ref string) (id string, isFound bool, err error) {
	target, err := c.lookupRef(ctx, ref)
	if errors.Is(err, errUnknownTarget) || (err == nil && target.Card == nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return target.Card.ID, true, nil
}

// resolveCardID turns a card id or a reference like LT-42 into the card's id; anything else is
// returned as it is, for the API to refuse.
func (c *Client) resolveCardID(ctx context.Context, ref string) (string, error) {
	if !cardRefPattern.MatchString(ref) {
		return ref, nil
	}
	id, isFound, err := c.findCardByRef(ctx, ref)
	if err == nil && !isFound {
		err = fmt.Errorf("no card %s on a board you are a member of", ref)
	}
	return id, err
}

// resolveBoardSlug returns the board a slug names, or "" when it names none.
func (c *Client) resolveBoardSlug(ctx context.Context, ref string) (string, error) {
	if !slugPattern.MatchString(ref) {
		return "", nil
	}
	target, err := c.lookupRef(ctx, ref)
	if errors.Is(err, errUnknownTarget) {
		return "", nil
	}
	return target.BoardID, err
}

// tokenizeRefs turns #LT-42 in a text the user writes into the #card:<id> token the web app
// stores, so that the reference follows the card and shows per reader. A reference that names no
// card of a board the user is a member of stays as written.
func (c *Client) tokenizeRefs(ctx context.Context, text string) (string, error) {
	var failure error
	tokenized := textRefPattern.ReplaceAllStringFunc(text, func(match string) string {
		id, isFound, err := c.findCardByRef(ctx, strings.TrimPrefix(match, "#"))
		if err != nil {
			failure = err
		}
		if !isFound {
			return match
		}
		return "#card:" + id
	})
	return tokenized, failure
}
