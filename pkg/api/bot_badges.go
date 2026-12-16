package api

import (
	"context"
	"maps"
	"slices"
)

// botBadge is what a summary of a bot (the actor of a change, an author, a member) adds to the
// bot's own name and icon so the UI can show it as "the person's avatar with the bot's icon
// overlapping". Only the owner's name and avatar are given, not their email, and only to
// logged-in viewers; a team's name goes to its members only, like in botOwnerColumns. See "Bot
// accounts" in docs/design.md.
type botBadge struct {
	Kind string `json:"kind" enum:"person,team" doc:"Whose the bot is: a person's or a team's."`
	// Owner is the person of a personal bot; null for a visitor who is not logged in and once the
	// bot has no owner any more.
	Owner *botBadgeOwner `json:"owner"`
	// TeamName is the name of the team of a team bot, for the members of that team only.
	TeamName *string `json:"team_name"`
}

type botBadgeOwner struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
}

// botBadgeKinds of a bot, as the owner column says.
const (
	botBadgePerson = "person"
	botBadgeTeam   = "team"
)

// botBadgesOf returns the badges of the bots among userIDs, by user id, as the viewer (nil for a
// visitor who is not logged in) may know them. It is one query however many ids
// there are, so the lists that carry summaries of users stay without a query per row.
func botBadgesOf(ctx context.Context, db querier, viewer *string, userIDs []string) (map[string]*botBadge, error) {
	badges := map[string]*botBadge{}
	if len(userIDs) == 0 {
		return badges, nil
	}
	rows, err := db.Query(ctx, `
		SELECT u.id, u.bot_owner_team_id IS NOT NULL, o.id, o.name, o.avatar_color, `+avatarURLColumn("o.")+`, t.name
		FROM users u
		LEFT JOIN users o ON o.id = u.bot_owner_user_id AND $2::uuid IS NOT NULL
		LEFT JOIN team_members tm ON tm.team_id = u.bot_owner_team_id AND tm.user_id = $2
		LEFT JOIN teams t ON t.id = tm.team_id
		WHERE u.is_bot AND u.id = ANY($1::uuid[])`, userIDs, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var botID string
		var isTeamBot bool
		var ownerID, ownerName, ownerColor, ownerAvatar, teamName *string
		if err := rows.Scan(&botID, &isTeamBot, &ownerID, &ownerName, &ownerColor, &ownerAvatar, &teamName); err != nil {
			return nil, err
		}
		badge := &botBadge{Kind: botBadgePerson, TeamName: teamName}
		if isTeamBot {
			badge.Kind = botBadgeTeam
		}
		if ownerID != nil {
			badge.Owner = &botBadgeOwner{ID: *ownerID, Name: *ownerName, AvatarColor: *ownerColor, AvatarURL: ownerAvatar}
		}
		badges[botID] = badge
	}
	return badges, rows.Err()
}

// attachBotBadges sets the badge of every item whose user is a bot. userOf returns the id of the
// user an item shows (empty for none, then the slot is not used) and where to put the badge.
func attachBotBadges[T any](ctx context.Context, db querier, viewer *string, items []T, userOf func(*T) (userID string, badge **botBadge)) error {
	userIDs := map[string]bool{}
	for i := range items {
		if userID, _ := userOf(&items[i]); userID != "" {
			userIDs[userID] = true
		}
	}
	badges, err := botBadgesOf(ctx, db, viewer, slices.Collect(maps.Keys(userIDs)))
	if err != nil {
		return err
	}
	for i := range items {
		if userID, slot := userOf(&items[i]); userID != "" {
			*slot = badges[userID]
		}
	}
	return nil
}
