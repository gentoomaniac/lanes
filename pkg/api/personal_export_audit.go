package api

import (
	"encoding/json"
	"time"
)

// What the personal data export (see "Personal data export" in docs/design.md) takes of the
// audit log. The stored rows are not copied: the details of a row the person acted in can hold
// other people's data (the new user's email in user.created, the other member in
// board.member_added, the other owner in board.transferred). So every kind is listed with what
// stays of it, and a kind that is not listed is left out, as is a details key that is not listed
// for its kind: what is new is private until someone decides otherwise.

// auditExportSide says what stays of a row on one side of the person's part in it.
type auditExportSide struct {
	// keep are the details keys copied as stored.
	keep []string
	// userKeys are details keys that hold a user id: kept when it is the person's own, else
	// replaced by other_user: true.
	userKeys []string
	// ownerKeys are details keys that hold a board owner ({user_id, team_id}), handled like userKeys
	// inside the object.
	ownerKeys []string
	// keepTargetID keeps the id of a board, team, token or invite that the row is about.
	keepTargetID bool
}

// auditExportRule has a side for each part the person can have in a row: the actor (the address
// is the person's own then) or the target of a row somebody else caused (an admin's change, a
// failed login, a reset). A side that is absent leaves the rows of that part out.
type auditExportRule struct {
	asActor, asTarget *auditExportSide
}

var (
	// kindOnly keeps the time and the kind, the target type and nothing of the details.
	kindOnly = &auditExportSide{}
	// ownRow is a row about the person that has no details worth keeping.
	ownRow = &auditExportRule{asActor: kindOnly, asTarget: kindOnly}
)

func ownDetails(keys ...string) *auditExportRule {
	return &auditExportRule{asActor: &auditExportSide{keep: keys}}
}

func objectChanges(keys ...string) *auditExportRule {
	return &auditExportRule{asActor: &auditExportSide{keep: keys, keepTargetID: true}}
}

// exportAuditKinds maps an audit kind to what the export keeps of it.
var exportAuditKinds = map[string]*auditExportRule{
	auditLogin:                     ownDetails("method", "provider", "second_factor", "recovery_codes_left"),
	auditLoginFailed:               {asTarget: &auditExportSide{keep: []string{"reason"}}},
	auditTwoFactorFailed:           {asTarget: &auditExportSide{keep: []string{"reason", "limit"}}},
	auditTwoFactorEnabled:          ownRow,
	auditTwoFactorDisabled:         ownRow,
	auditTwoFactorCodesRegenerated: ownRow,
	auditLogout:                    ownDetails(),
	auditSudo:                      ownDetails("method", "provider"),
	auditSudoFailed:                ownRow,
	auditSessionEnded:              ownDetails("device", "auth_method"),
	auditOtherSessionsEnded:        ownDetails("sessions_ended", "push_subscriptions_dropped"),
	auditSignedOutEverywhere:       ownDetails("tokens_revoked", "bot_tokens_revoked", "sessions_ended", "invites_revoked", "identities_unlinked"),
	auditAccountCreated:            ownDetails("method", "provider", "first_account"),
	auditPasswordChanged:           ownDetails("other_sessions_revoked"),
	auditResetRequested:            {asActor: kindOnly, asTarget: kindOnly},
	auditPasswordReset:             ownDetails("sessions_revoked", "tokens_revoked", "bot_tokens_revoked", "identities_unlinked", "invites_revoked"),
	auditIdentityLinked:            ownDetails("provider", "issuer", "by"),
	auditIdentityUnlinked:          ownDetails("provider"),
	auditGroupsSynced:              ownDetails("provider", "added", "changed", "removed", "kept", "admin"),
	auditGroupsUnreadable:          ownDetails("provider", "reason", "admin"),
	// The secret of a token is never in the log; the owner of a bot's token is another account.
	auditTokenCreated: {asActor: &auditExportSide{keep: []string{"name", "scope", "expires_at"}, keepTargetID: true}},
	auditTokenRevoked: {asActor: &auditExportSide{keepTargetID: true}},

	// An admin's changes to the account: the details are the person's own old and new values.
	auditUserUpdated: {
		asActor: kindOnly,
		asTarget: &auditExportSide{keep: []string{
			"is_admin", "admin_from_groups", "deactivated", "storage_limit_mb", "password_set",
			"sessions_revoked", "tokens_revoked", "reason",
		}},
	},
	auditUserCreated:       ownRow,
	auditTwoFactorReset:    ownRow,
	auditUserAvatarRemoved: ownRow,
	auditBotCreated:        {asActor: kindOnly},
	auditBotUpdated:        {asActor: kindOnly},
	auditBotDeleted:        {asActor: kindOnly},

	auditInviteCreated: objectChanges("team_id", "expires_in_hours", "max_uses", "emails"),
	auditInviteRevoked: objectChanges("team_id"),

	auditBoardVisibility:         objectChanges("old", "new", "as_admin"),
	auditBoardActivityVisibility: objectChanges("old", "new", "as_admin"),
	auditBoardLinkPreviews:       objectChanges("old", "new", "as_admin"),
	auditBoardArchived:           objectChanges("as_admin"),
	auditBoardRestored:           objectChanges("as_admin"),
	auditBoardDeleted:            objectChanges("title", "as_admin"),
	auditBoardAdminJoined:        objectChanges("as_owner"),
	auditBoardTransferred: {asActor: &auditExportSide{
		keep:         []string{"as_admin", "rules_reassigned", "cleanups_reassigned", "rules_flagged", "cleanups_flagged"},
		ownerKeys:    []string{"from", "to"},
		keepTargetID: true,
	}},
	auditAutomationSaved:   objectChanges(),
	auditAutomationRemoved: objectChanges(),
	auditBoardMemberAdded:  {asActor: &auditExportSide{keep: []string{"role"}, userKeys: []string{"user_id"}, keepTargetID: true}},
	auditBoardMemberRole:   {asActor: &auditExportSide{keep: []string{"role"}, userKeys: []string{"user_id"}, keepTargetID: true}},
	auditBoardMemberRemoved: {asActor: &auditExportSide{
		keep: []string{"role"}, userKeys: []string{"user_id"}, keepTargetID: true,
	}},
	auditBoardTeamAdded:   objectChanges("team_id", "role"),
	auditBoardTeamRole:    objectChanges("team_id", "role"),
	auditBoardTeamRemoved: objectChanges("team_id", "role"),

	auditTeamCreated: objectChanges("name"),
	auditTeamUpdated: objectChanges("name", "description"),
	auditTeamDeleted: objectChanges("name", "boards_deleted"),
	auditTeamMemberAdded: {asActor: &auditExportSide{
		keep: []string{"role"}, userKeys: []string{"user_id"}, keepTargetID: true,
	}},
	auditTeamMemberRole: {asActor: &auditExportSide{
		keep: []string{"role"}, userKeys: []string{"user_id"}, keepTargetID: true,
	}},
	auditTeamMemberRemoved: {asActor: &auditExportSide{
		keep: []string{"role", "removed_with"}, userKeys: []string{"user_id"}, keepTargetID: true,
	}},
}

// exportAuditKindsLeftOut are the kinds that are no part of the export on purpose: they have no
// person (instance settings, anonymous attempts) or are the export's own rows.
var exportAuditKindsLeftOut = map[string]string{
	auditLoginThrottled:      "no account, only the address that was throttled",
	auditOIDCFailed:          "no account, an anonymous sign-in attempt",
	auditInviteClaimed:       "anonymous, the person who claims it is the registration row",
	auditBoardSlugReleased:   "instance board addresses, not about the account",
	auditSettingChanged:      "instance settings of an admin",
	auditGroupMappings:       "instance settings of an admin",
	auditPushKeysRotated:     "instance settings of an admin",
	auditLinkPreviewsCleaned: "instance maintenance of an admin",
	auditExportStarted:       "written around the stream, not part of it",
	auditExported:            "written around the stream, not part of it",
	auditExportFailed:        "written around the stream, not part of it",
	auditExportCancelled:     "written around the stream, not part of it",
	auditExportRefused:       "written around the stream, not part of it",
}

// exportedAudit is one audit row as it appears in the file.
type exportedAudit struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// Role is actor (the person did it) or target (somebody else did it to the account).
	Role string `json:"role"`
	// ActorKind says who acted on the account (person, bot, token) without naming them; only on
	// rows where the person is the target.
	ActorKind  string         `json:"actor_kind,omitempty"`
	Address    *string        `json:"address"`
	TargetType string         `json:"target_type"`
	TargetID   *string        `json:"target_id,omitempty"`
	Details    map[string]any `json:"details"`
}

// storedAudit is an audit row as stored.
type storedAudit struct {
	at         time.Time
	actorID    *string
	actorKind  string
	address    string
	kind       string
	targetType string
	targetID   string
	details    []byte
}

// exportAuditRow turns a stored row into what the file shows, or reports that the row is left
// out. Rows are selected by the person's id as actor or as target of a user, so the person is
// one of the two.
func exportAuditRow(row storedAudit, callerID string) (exported exportedAudit, isKept bool) {
	rule, ok := exportAuditKinds[row.kind]
	if !ok {
		return exportedAudit{}, false
	}
	isActor := row.actorID != nil && *row.actorID == callerID
	side := rule.asTarget
	exported = exportedAudit{At: row.at.UTC(), Kind: row.kind, Role: "target", ActorKind: row.actorKind, TargetType: row.targetType}
	if isActor {
		side = rule.asActor
		exported.Role, exported.ActorKind = "actor", ""
		exported.Address = &row.address
	}
	if side == nil {
		return exportedAudit{}, false
	}
	if side.keepTargetID || (row.targetType == auditTargetUser && row.targetID == callerID) {
		exported.TargetID = &row.targetID
	}
	exported.Details = side.filter(row.details, callerID)
	return exported, true
}

// filter returns the details the side keeps. An unreadable details value keeps nothing.
func (side *auditExportSide) filter(stored []byte, callerID string) map[string]any {
	kept := map[string]any{}
	var details map[string]json.RawMessage
	if json.Unmarshal(stored, &details) != nil {
		return kept
	}
	for _, key := range side.keep {
		if value, ok := details[key]; ok {
			kept[key] = value
		}
	}
	for _, key := range side.userKeys {
		if value, ok := details[key]; ok {
			keepOwnUser(kept, key, value, callerID)
		}
	}
	for _, key := range side.ownerKeys {
		var owner map[string]json.RawMessage
		if value, ok := details[key]; ok && json.Unmarshal(value, &owner) == nil {
			ownerOut := map[string]any{}
			if teamID, ok := owner["team_id"]; ok {
				ownerOut["team_id"] = teamID
			}
			if userID, ok := owner["user_id"]; ok {
				keepOwnUser(ownerOut, "user_id", userID, callerID)
			}
			kept[key] = ownerOut
		}
	}
	return kept
}

// keepOwnUser copies a user id into details when it is the caller's, and notes that another
// person was there otherwise. A null id (an owner that is a team) is nobody.
func keepOwnUser(details map[string]any, key string, value json.RawMessage, callerID string) {
	var id *string
	if json.Unmarshal(value, &id) != nil || id == nil {
		return
	}
	if *id == callerID {
		details[key] = value
		return
	}
	details["other_user"] = true
}
