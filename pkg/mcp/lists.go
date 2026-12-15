package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerListTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "create_list", "Add a list at the end of a board.", false, createList)
	addTool(server, clients, "rename_list", "Rename a list. Give the list by id, or by title together with its board.", false, renameList)
	addTool(server, clients, "archive_list",
		"Archive a list with its cards. Give the list by id, or by title together with its board.",
		false, archiveList)
}

type createListIn struct {
	Board string `json:"board" jsonschema:"board id or title"`
	Title string `json:"title"`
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
	return listOut{ID: list.ID, Title: list.Title}, nil
}

type renameListIn struct {
	List  string `json:"list" jsonschema:"list id or title"`
	Board string `json:"board,omitempty" jsonschema:"board id or title; needed when the list is given by title"`
	Title string `json:"title" jsonschema:"the new title"`
}

func renameList(ctx context.Context, c *Client, in renameListIn) (listOut, error) {
	return patchList(ctx, c, in.Board, in.List, map[string]any{"title": in.Title})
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
