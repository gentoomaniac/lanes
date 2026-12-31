package mcp

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The board log as a tool, see "Board log" in docs/design.md. It is a list read page by page,
// so it is no resource (resources have a size cap and no paging). It only calls the API with the
// caller's token, which decides who may read the log.

func registerBoardLogTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "get_board_log",
		"Read the log of a board, newest first: who created, renamed, archived, moved or deleted lists, added, removed or changed members and teams, "+
			"created or deleted cards, changed labels, settings and automation, and moved cards between boards. Members the board's activity setting shows "+
			"changes to only. `type` narrows it to groups separated by commas (lists, people, cards, board, labels, automation); "+
			"pass next_cursor as `cursor` for older rows.",
		true, getBoardLog)
}

type getBoardLogIn struct {
	Board  string `json:"board" jsonschema:"board id, slug or title"`
	Type   string `json:"type,omitempty" jsonschema:"groups to show, separated by commas: lists, people, cards, board, labels, automation (default all)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many rows to return (default and at most 50)"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page, to get older rows"`
}

type boardLogItemOut struct {
	ID     string         `json:"id"`
	Kind   string         `json:"kind" jsonschema:"what happened, such as list_renamed or board_member_removed"`
	At     string         `json:"at"`
	Actor  string         `json:"actor,omitempty" jsonschema:"who did it; empty when nobody did, such as a retired bot or an automation of a team"`
	CardID string         `json:"card_id,omitempty"`
	Card   string         `json:"card,omitempty"`
	Person string         `json:"subject_user_name,omitempty" jsonschema:"the person a members row is about"`
	Team   string         `json:"subject_team_name,omitempty" jsonschema:"the team a team row is about, when you may know it"`
	Data   map[string]any `json:"data" jsonschema:"what the row says; ids, titles as they were written and old and new values"`
}

type boardLogOut struct {
	Items      []boardLogItemOut `json:"items"`
	HasMore    bool              `json:"has_more"`
	NextCursor string            `json:"next_cursor,omitempty" jsonschema:"pass as cursor to get the next page"`
}

func getBoardLog(ctx context.Context, c *Client, in getBoardLogIn) (boardLogOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return boardLogOut{}, err
	}
	query := url.Values{}
	if in.Type != "" {
		query.Set("type", in.Type)
	}
	if in.Limit > 0 {
		query.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Cursor != "" {
		before, beforeAt, err := parseLogCursor(in.Cursor)
		if err != nil {
			return boardLogOut{}, err
		}
		query.Set("before", before)
		query.Set("before_at", beforeAt)
	}
	var page struct {
		Items []struct {
			ID              string         `json:"id"`
			Kind            string         `json:"kind"`
			CreatedAt       string         `json:"created_at"`
			UserName        *string        `json:"user_name"`
			CardID          *string        `json:"card_id"`
			CardTitle       *string        `json:"card_title"`
			SubjectUserName *string        `json:"subject_user_name"`
			SubjectTeamName *string        `json:"subject_team_name"`
			Data            map[string]any `json:"data"`
		} `json:"items"`
		HasMore bool `json:"has_more"`
	}
	if err := c.get(ctx, "/api/boards/"+boardID+"/log", query, &page); err != nil {
		return boardLogOut{}, err
	}
	out := boardLogOut{Items: []boardLogItemOut{}, HasMore: page.HasMore}
	for _, item := range page.Items {
		out.Items = append(out.Items, boardLogItemOut{
			ID: item.ID, Kind: item.Kind, At: item.CreatedAt, Actor: deref(item.UserName), CardID: deref(item.CardID),
			Card: deref(item.CardTitle), Person: deref(item.SubjectUserName), Team: deref(item.SubjectTeamName), Data: item.Data,
		})
	}
	if last := len(page.Items) - 1; page.HasMore && last >= 0 {
		out.NextCursor = page.Items[last].ID + "@" + page.Items[last].CreatedAt
	}
	return out, nil
}

// parseLogCursor splits a cursor "<row id>@<time>", which is what the API's before and before_at
// make together: the row alone cannot continue the page when rows share their time.
func parseLogCursor(cursor string) (before, beforeAt string, err error) {
	before, beforeAt, found := strings.Cut(cursor, "@")
	if _, numberErr := strconv.ParseInt(before, 10, 64); !found || numberErr != nil {
		return "", "", fmt.Errorf("cursor %q is not a next_cursor of get_board_log", cursor)
	}
	if _, timeErr := time.Parse(time.RFC3339Nano, beforeAt); timeErr != nil {
		return "", "", fmt.Errorf("cursor %q is not a next_cursor of get_board_log", cursor)
	}
	return before, beforeAt, nil
}

// deref is the text of a nullable field of the API, empty for null.
func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
