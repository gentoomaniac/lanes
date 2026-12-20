package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools of a board's people, see "Boards, members and roles" in docs/design.md. They only call
// the API with the caller's token, which decides who may add, change and remove members.

func registerBoardMemberTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "add_board_member",
		"Give a person access to a board, as an editor or a viewer (editors only). The person is a user id or an email address. "+
			"This shares the board, so do it only when the person you work for asks.",
		false, addBoardMember)
	addTool(server, clients, "set_board_member_role",
		"Change the role of a board member to editor or viewer (editors only). Give the member by id, name, email or \"me\"; by id or email if names repeat.",
		false, setBoardMemberRole)
	addTool(server, clients, "remove_board_member",
		"Take a member's access to a board away, or leave the board yourself with \"me\" (editors may remove others). Give the member by id, name, "+
			"email or \"me\"; by id or email if names repeat. Their cards stay; they lose access at once. Do it only when the person you work for asks.",
		false, removeBoardMember)
}

type addBoardMemberIn struct {
	Board string `json:"board" jsonschema:"board id, slug or title"`
	User  string `json:"user" jsonschema:"user id or email address of the person to add"`
	Role  string `json:"role" jsonschema:"editor or viewer"`
}

func addBoardMember(ctx context.Context, c *Client, in addBoardMemberIn) (boardMemberOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return boardMemberOut{}, err
	}
	body := map[string]string{"role": in.Role}
	if isID(in.User) {
		body["user_id"] = in.User
	} else {
		body["email"] = in.User
	}
	var member apiBoardMember
	if err := c.post(ctx, "/api/boards/"+boardID+"/members", body, &member); err != nil {
		return boardMemberOut{}, err
	}
	return boardMemberOut{ID: member.UserID, Name: member.Name, Role: member.Role}, nil
}

type setBoardMemberRoleIn struct {
	Board  string `json:"board" jsonschema:"board id, slug or title"`
	Member string `json:"member" jsonschema:"a member of the board, by id, name, email or \"me\""`
	Role   string `json:"role" jsonschema:"editor or viewer"`
}

func setBoardMemberRole(ctx context.Context, c *Client, in setBoardMemberRoleIn) (boardMemberOut, error) {
	boardID, memberID, err := c.resolveBoardMember(ctx, in.Board, in.Member)
	if err != nil {
		return boardMemberOut{}, err
	}
	var member apiBoardMember
	if err := c.patch(ctx, "/api/boards/"+boardID+"/members/"+memberID, map[string]string{"role": in.Role}, &member); err != nil {
		return boardMemberOut{}, err
	}
	return boardMemberOut{ID: member.UserID, Name: member.Name, Role: member.Role}, nil
}

type removeBoardMemberIn struct {
	Board  string `json:"board" jsonschema:"board id, slug or title"`
	Member string `json:"member" jsonschema:"a member of the board, by id, name, email or \"me\""`
}

func removeBoardMember(ctx context.Context, c *Client, in removeBoardMemberIn) (removedOut, error) {
	boardID, memberID, err := c.resolveBoardMember(ctx, in.Board, in.Member)
	if err != nil {
		return removedOut{}, err
	}
	if err := c.delete(ctx, "/api/boards/"+boardID+"/members/"+memberID); err != nil {
		return removedOut{}, err
	}
	return removedOut{ID: memberID}, nil
}

// resolveBoardMember turns a board and one of its members, given by id, name, email or "me", into ids.
func (c *Client) resolveBoardMember(ctx context.Context, boardRef, memberRef string) (boardID, memberID string, err error) {
	boardID, err = c.resolveBoard(ctx, boardRef)
	if err != nil {
		return "", "", err
	}
	view, err := c.board(ctx, boardID)
	if err != nil {
		return "", "", err
	}
	ids, err := c.memberIDs(ctx, view, []string{memberRef})
	if err != nil {
		return "", "", err
	}
	return boardID, ids[0], nil
}
