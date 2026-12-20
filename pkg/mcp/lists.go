package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerListTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "create_list",
		"Add a list at the end of a board. done=true marks it as a done list, whose cards count as done.", false, createList)
	addTool(server, clients, "rename_list",
		"Rename a list and/or mark it as a done list or not. Give the list by id, or by title together with its board.", false, renameList)
	addTool(server, clients, "archive_list",
		"Archive a list with its cards. Give the list by id, or by title together with its board.",
		false, archiveList)
	addTool(server, clients, "watch_list",
		"Watch a list to get notifications about its cards, or stop watching it. Members of the board only. Give the list by id, or by title together with its board.",
		false, watchList)
}

type createListIn struct {
	Board string `json:"board" jsonschema:"board id or title"`
	Title string `json:"title"`
	Done  bool   `json:"done,omitempty" jsonschema:"mark the new list as a done list, whose cards count as done"`
}

type listOut struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func createList(ctx context.Context, c *Client, in createListIn) (listOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return listOut{}, err
	}
	var list apiList
	if err := c.post(ctx, "/api/boards/"+boardID+"/lists", map[string]string{"title": in.Title}, &list); err != nil {
		return listOut{}, err
	}
	if in.Done {
		// The create route has no is_done. An error result carries no output, so the message names the list.
		if err := c.patch(ctx, "/api/lists/"+list.ID, map[string]any{"is_done": true}, nil); err != nil {
			return listOut{}, fmt.Errorf("list %q (id %s) was created, but not marked as done: %w", list.Title, list.ID, err)
		}
	}
	return listOut{ID: list.ID, Title: list.Title}, nil
}

type renameListIn struct {
	List  string  `json:"list" jsonschema:"list id or title"`
	Board string  `json:"board,omitempty" jsonschema:"board id or title; needed when the list is given by title"`
	Title *string `json:"title,omitempty" jsonschema:"the new title"`
	Done  *bool   `json:"done,omitempty" jsonschema:"true marks the list as a done list, whose cards count as done; false unmarks it"`
}

func renameList(ctx context.Context, c *Client, in renameListIn) (listOut, error) {
	patch := map[string]any{}
	if in.Title != nil {
		patch["title"] = *in.Title
	}
	if in.Done != nil {
		patch["is_done"] = *in.Done
	}
	if len(patch) == 0 {
		return listOut{}, errors.New("give a new title, done, or both")
	}
	return patchList(ctx, c, in.Board, in.List, patch)
}

type archiveListIn struct {
	List  string `json:"list" jsonschema:"list id or title"`
	Board string `json:"board,omitempty" jsonschema:"board id or title; needed when the list is given by title"`
}

func archiveList(ctx context.Context, c *Client, in archiveListIn) (listOut, error) {
	return patchList(ctx, c, in.Board, in.List, map[string]any{"archived": true})
}

func patchList(ctx context.Context, c *Client, boardRef, listRef string, patch map[string]any) (listOut, error) {
	list, err := c.findList(ctx, boardRef, listRef)
	if err != nil {
		return listOut{}, err
	}
	var changed apiList
	if err := c.patch(ctx, "/api/lists/"+list.ID, patch, &changed); err != nil {
		return listOut{}, err
	}
	return listOut{ID: changed.ID, Title: changed.Title}, nil
}

type watchListIn struct {
	List     string `json:"list" jsonschema:"list id or title"`
	Board    string `json:"board,omitempty" jsonschema:"board id, slug or title; needed when the list is given by title"`
	Watching bool   `json:"watching" jsonschema:"true watches the list, false stops watching it"`
}

type watchListOut struct {
	ID       string `json:"id"`
	Watching bool   `json:"watching"`
}

func watchList(ctx context.Context, c *Client, in watchListIn) (watchListOut, error) {
	list, err := c.findList(ctx, in.Board, in.List)
	if err != nil {
		return watchListOut{}, err
	}
	path := "/api/lists/" + list.ID + "/watch"
	if in.Watching {
		err = c.put(ctx, path)
	} else {
		err = c.delete(ctx, path)
	}
	return watchListOut{ID: list.ID, Watching: in.Watching}, err
}
