package mcp

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools of a list's clean-up (archive the cards that stayed N days), see "Clean-up after N
// days" in docs/design.md. They only call the API with the caller's token, which decides who may
// set one (editors, not bots; a bot may remove one).

func registerListCleanupTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "get_list_cleanup",
		"Read the clean-up of a list: the cards that have been in the list for more than N days are archived. cleanup is null for a list without one. "+
			"Give the list by id, or by title together with its board.", true, getListCleanup)
	addTool(server, clients, "set_list_cleanup",
		"Set the clean-up of a list to archive cards after `days` (1 to 365) in the list, replacing the one it has; you become the person whose rights it runs with. "+
			"Editors only, and not for bots. Check the effect first with preview_list_cleanup.", false, setListCleanup)
	addTool(server, clients, "remove_list_cleanup",
		"Remove the clean-up of a list. Editors only.", false, removeListCleanup)
	addTool(server, clients, "preview_list_cleanup",
		"Count the open cards of a list that a clean-up of `days` would archive right now. Editors only.", true, previewListCleanup)
}

type listCleanupOut struct {
	Days         int                 `json:"days" jsonschema:"cards that have been in the list for more than this many days are archived"`
	CreatedBy    automationPersonOut `json:"created_by" jsonschema:"saved the clean-up first"`
	UpdatedBy    automationPersonOut `json:"updated_by" jsonschema:"saved the clean-up last; it runs with their rights"`
	Paused       bool                `json:"paused" jsonschema:"the clean-up does not run"`
	PausedReason string              `json:"paused_reason,omitempty" jsonschema:"editors only: inactive, not_editor or needs_review, as for a rule"`
}

type listCleanupAnswer struct {
	Cleanup *listCleanupOut `json:"cleanup" jsonschema:"null when the list has none"`
}

type listCleanupIn struct {
	List  string `json:"list" jsonschema:"list id or title"`
	Board string `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title"`
}

func getListCleanup(ctx context.Context, c *Client, in listCleanupIn) (listCleanupAnswer, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return listCleanupAnswer{}, err
	}
	var out listCleanupAnswer
	err = c.get(ctx, "/api/lists/"+list.ID+"/cleanup", nil, &out)
	return out, err
}

type setListCleanupIn struct {
	List  string `json:"list" jsonschema:"list id or title"`
	Board string `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title"`
	Days  int    `json:"days" jsonschema:"1 to 365"`
}

func setListCleanup(ctx context.Context, c *Client, in setListCleanupIn) (listCleanupAnswer, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return listCleanupAnswer{}, err
	}
	var out listCleanupAnswer
	err = c.putJSON(ctx, "/api/lists/"+list.ID+"/cleanup", map[string]any{"days": in.Days}, &out)
	return out, err
}

func removeListCleanup(ctx context.Context, c *Client, in listCleanupIn) (removedOut, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return removedOut{}, err
	}
	if err := c.delete(ctx, "/api/lists/"+list.ID+"/cleanup"); err != nil {
		return removedOut{}, err
	}
	return removedOut{ID: list.ID}, nil
}

type previewListCleanupIn struct {
	List  string `json:"list" jsonschema:"list id or title"`
	Board string `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title"`
	Days  int    `json:"days" jsonschema:"1 to 365"`
}

type previewListCleanupOut struct {
	Count int `json:"count" jsonschema:"how many open cards of the list it would archive now"`
}

func previewListCleanup(ctx context.Context, c *Client, in previewListCleanupIn) (previewListCleanupOut, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return previewListCleanupOut{}, err
	}
	var out previewListCleanupOut
	err = c.get(ctx, "/api/lists/"+list.ID+"/cleanup/preview", queryOf("days", strconv.Itoa(in.Days)), &out)
	return out, err
}
