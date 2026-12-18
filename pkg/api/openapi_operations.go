package api

import "net/http"

// operationDocs describes every documented route, keyed by its mux pattern. The descriptions
// are read by people and by LLM agents choosing a tool: say what the call does and when to use
// it. Ids of cards, lists, boards and so on are UUIDs.
var operationDocs = map[string]operationDoc{
	// Account and session
	"GET /api/auth/registration":              {ID: "getRegistration", Desc: "Tell how people can sign up (open, invite or admin mode), whether the server can send mail and the instance's default colour theme. Use before showing a sign-up form.", Response: registrationInfo{}},
	"POST /api/auth/register":                 {ID: "register", Desc: "Create an account and log in; sets the session cookie. Needs an invite_token when the server is in invite mode.", Body: registerRequest{}, Required: []string{"email", "name", "password"}, Response: user{}, Status: http.StatusCreated},
	"POST /api/auth/login":                    {ID: "login", Desc: "Log in with email and password; sets the session cookie. Scripts should use an API token instead.", Body: loginRequest{}, Required: []string{"email", "password"}, Response: user{}},
	"POST /api/auth/logout":                   {ID: "logout", Desc: "End the current login session. Answers 204, or 200 with end_session_url when the login came from the OIDC provider and the instance signs out there too: the browser then goes to that address. Not available with an API token."},
	"POST /api/auth/forgot":                   {ID: "requestPasswordReset", Desc: "Mail a password reset link to an address. Answers 202 whether or not the address has an account.", Body: forgotPasswordRequest{}, Required: []string{"email"}, Response: statusResponse{}, Status: http.StatusAccepted},
	"POST /api/auth/reset":                    {ID: "resetPassword", Desc: "Set a new password with the token from a reset mail; ends all sessions and API tokens of the user and of its personal bots, and unlinks its external logins.", Body: resetPasswordRequest{}, Required: []string{"token", "password"}},
	"GET /api/me":                             {ID: "getMe", Desc: "Get the user the credentials belong to, including their colour theme (empty: the instance default applies). Use to check that a token works."},
	"PATCH /api/me":                           {ID: "updateMe", Desc: "Change the name, light or dark mode (theme), colour theme (color_theme), use_board_themes, show_board_backgrounds, show_link_previews, cards_table (standard or compact) or avatar colour, or the password (needs current_password). Not available with an API token.", Body: patchMeRequest{}, Response: user{}},
	"GET /api/me/identities":                  {ID: "listIdentities", Desc: "List the external accounts (single sign-on) linked to the user, and whether the user has a password. Not available with an API token.", Response: identitiesResponse{}},
	"DELETE /api/me/identities/{provider}":    {ID: "unlinkIdentity", Desc: "Unlink an external account; 409 while the user has no password, because they could not log in any more. Not available with an API token."},
	"POST /api/me/identities/{provider}/link": {ID: "linkIdentity", Desc: "Start adding an external account (single sign-on) to the user: returns the provider's sign-in address to send the browser to; the account is linked when the browser comes back. Needs a confirmed password (403 password_required) or a recent sign-in at the provider. Not available with an API token.", Body: oidcStartRequest{}, Response: oidcStartResponse{}},
	"POST /api/me/sudo/oidc":                  {ID: "confirmWithProvider", Desc: "Start confirming the identity by signing in again at the external provider, for accounts without a password; returns the provider's sign-in address. When the browser comes back, the session is in the same state as after confirmPassword. Not available with an API token.", Body: oidcStartRequest{}, Response: oidcStartResponse{}},
	"POST /api/me/sudo":                       {ID: "confirmPassword", Desc: "Confirm the password to open a 10 minute window in which the session may do sensitive things (publish a board, create API tokens, transfer a board, make a team admin); those fail with 403 and code password_required before. 429 after 10 attempts per hour. Not available with an API token.", Body: sudoRequest{}, Required: []string{"password"}, Response: sudoResponse{}},
	"GET /api/users":                          {ID: "searchUsers", Desc: "Find active users by part of their name or email, for example to add them to a card, board or team.", Query: []queryParam{{"q", "string", "Text to look for in name or email."}}, Response: []userSearchResult{}},
	"PUT /api/me/avatar":                      {ID: "setAvatar", Desc: "Set the user's avatar from a PNG, JPEG, GIF or still WebP picture (multipart/form-data, part \"file\"; at most 5 MB and 4096 x 4096 pixels). It is cropped to a square and scaled to 256 x 256.", Upload: true, Response: user{}},
	"DELETE /api/me/avatar":                   {ID: "removeAvatar", Desc: "Remove the user's avatar; the initials show again.", Response: user{}},
	"GET /api/users/{id}/avatar":              {ID: "getAvatar", Desc: "Download a user's avatar as a PNG, at the avatar_url of the user. 404 without an avatar.", Query: []queryParam{{"v", "string", "The version from avatar_url; tells a replaced picture from the old one."}}, RawContentType: "image/png"},
	"GET /api/me/events": {
		ID: "streamEvents", Desc: "Open a Server-Sent Events stream of live changes: board events for ?board=<id>, new notifications and chat events. The stream ends when the token or session is revoked.",
		Query: []queryParam{{"board", "string", "Also stream the changes of this board (id)."}}, RawContentType: "text/event-stream",
	},
	"GET /api/me/board-access": {
		ID: "getBoardAccess", Desc: "Tell which of the given boards the user can still open. The app uses it to delete saved copies of boards it lost access to.",
		Query: []queryParam{{"boards", "string", "Comma-separated board ids, at most 200."}}, Response: boardAccessResponse{},
	},
	"GET /api/me/notification-settings":   {ID: "getNotificationSettings", Desc: "Get which things the user watches automatically, which events their browser shows as desktop notifications and the mail copy switches (mail_confirmed is read only).", Response: notificationSettings{}},
	"PATCH /api/me/notification-settings": {ID: "updateNotificationSettings", Desc: "Change the watching, desktop notification and mail copy switches; absent fields stay as they are. Turning mail copies on or changing the other mail_ fields needs the login session (403 with an API token); a token may turn copies off. Turning copies on while the address is not confirmed changes nothing, mails a confirmation link and answers 409 with confirmation_sent.", Body: patchNotificationSettingsRequest{}, Response: notificationSettings{}},

	// API tokens
	"POST /api/me/sign-out-everywhere": {ID: "signOutEverywhere", Desc: "Breach button: end every session of the user (this one too), their API tokens, the tokens of their personal bots and the invite links they made; unlink_providers also unlinks Google, GitHub and single sign-on logins (409 without a password). Needs a confirmed password (403 password_required, see confirmPassword). Mails the user while email is on. Not available with an API token.", Body: signOutEverywhereRequest{}, Status: http.StatusNoContent},
	"GET /api/me/tokens":               {ID: "listApiTokens", Desc: "List the user's active API tokens (never the secrets). Not available with an API token.", Response: []apiToken{}},
	"POST /api/me/tokens":              {ID: "createApiToken", Desc: "Create an API token; the secret is in this response only. At most 50 active tokens (409). Needs a confirmed password (403 password_required, see confirmPassword). Not available with an API token.", Body: createAPITokenRequest{}, Required: []string{"name"}, Response: createdAPIToken{}, Status: http.StatusCreated},
	"DELETE /api/me/tokens/{id}":       {ID: "revokeApiToken", Desc: "Revoke an API token at once. Not available with an API token."},

	// Bot accounts
	"GET /api/bots":                          {ID: "listBots", Desc: "List the bots the user owns, or those of the team named by team_id (team owners and admins). Bots are accounts for API tokens only. Not available with an API token.", Query: []queryParam{{"team_id", "string", "List this team's bots instead of the user's own."}}, Response: []bot{}},
	"POST /api/bots":                         {ID: "createBot", Desc: "Create a bot owned by the user, or by a team when team_id is given (team owners and admins). At most 20 per owner (409). Not available with an API token.", Body: createBotRequest{}, Required: []string{"name"}, Response: bot{}, Status: http.StatusCreated},
	"PATCH /api/bots/{id}":                   {ID: "updateBot", Desc: "Rename a bot, disable or enable it. Disabling revokes all its tokens; an instance admin's disabling can only be undone by an admin (403). Owners only (404 for others). Not available with an API token.", Body: patchBotRequest{}, Response: bot{}},
	"DELETE /api/bots/{id}":                  {ID: "deleteBot", Desc: "Delete a bot with its tokens, memberships, comments and chat messages. Owners only. Not available with an API token."},
	"PUT /api/bots/{id}/avatar":              {ID: "setBotAvatar", Desc: "Set the bot's icon like the user's avatar (setAvatar: same formats, limits and cropping, and the same upload rate limit of the caller). Owners only, team owners and admins for a team bot (404 for others). Without an icon the UI draws a default. Not available with an API token.", Upload: true, Response: bot{}},
	"DELETE /api/bots/{id}/avatar":           {ID: "removeBotAvatar", Desc: "Remove the bot's icon; the default shows again. Owners only. Not available with an API token.", Response: bot{}},
	"GET /api/bots/{id}/tokens":              {ID: "listBotTokens", Desc: "List a bot's active API tokens (never the secrets). Not available with an API token.", Response: []apiToken{}},
	"POST /api/bots/{id}/tokens":             {ID: "createBotToken", Desc: "Create an API token that acts as the bot; the secret is in this response only. 409 for a disabled bot or at 50 tokens. Needs a confirmed password (see confirmPassword). Not available with an API token.", Body: createAPITokenRequest{}, Required: []string{"name"}, Response: createdAPIToken{}, Status: http.StatusCreated},
	"DELETE /api/bots/{id}/tokens/{tokenId}": {ID: "revokeBotToken", Desc: "Revoke a bot's API token at once. Not available with an API token."},

	// Teams
	"GET /api/teams":                          {ID: "listTeams", Desc: "List the teams the user belongs to.", Response: []team{}},
	"POST /api/teams":                         {ID: "createTeam", Desc: "Create a team.", Body: createTeamRequest{}, Required: []string{"name"}, Response: team{}, Status: http.StatusCreated},
	"GET /api/teams/{id}":                     {ID: "getTeam", Desc: "Get a team with its members.", Response: team{}},
	"PATCH /api/teams/{id}":                   {ID: "updateTeam", Desc: "Rename a team or change its description.", Body: patchTeamRequest{}, Response: team{}},
	"DELETE /api/teams/{id}":                  {ID: "deleteTeam", Desc: "Delete a team."},
	"POST /api/teams/{id}/members":            {ID: "addTeamMember", Desc: "Add a user to a team by user_id or email, with a role. From a login session granting admin or owner needs a confirmed password (403 password_required, see confirmPassword).", Body: memberRequest{}, Required: []string{"role"}, Response: teamMember{}, Status: http.StatusCreated},
	"PATCH /api/teams/{id}/members/{userId}":  {ID: "updateTeamMember", Desc: "Change the role of a team member. From a login session granting admin or owner needs a confirmed password (403 password_required, see confirmPassword).", Body: patchTeamMemberRequest{}, Required: []string{"role"}, Response: teamMember{}},
	"DELETE /api/teams/{id}/members/{userId}": {ID: "removeTeamMember", Desc: "Remove a member from a team, or leave it yourself."},

	// Invites
	"GET /api/invites":         {ID: "listInvites", Desc: "List invite links the user may manage, newest first.", Query: []queryParam{{"team_id", "string", "Only the links of this team."}}, Response: []invite{}},
	"POST /api/invites":        {ID: "createInvite", Desc: "Create an invite link for the server or a team, optionally mailing it. The token is in this response only.", Body: createInviteRequest{}, Response: createdInvite{}, Status: http.StatusCreated},
	"DELETE /api/invites/{id}": {ID: "revokeInvite", Desc: "Revoke an invite link."},
	"GET /api/invites/{token}": {ID: "getInviteInfo", Desc: "Check an invite link and see which team it leads to.", Response: inviteInfo{}},

	// Boards
	"GET /api/boards":                          {ID: "listBoards", Desc: "List the boards the user is a member of, grouped into personal, team, shared and starred, plus the recently viewed ones. Start here to find a board id.", Response: boardListing{}},
	"POST /api/boards":                         {ID: "createBoard", Desc: "Create a board owned by the caller or by a team the caller is in (owner_team_id); visibility defaults to members.", Body: createBoardRequest{}, Required: []string{"title"}, Response: board{}, Status: http.StatusCreated},
	"GET /api/boards/archived":                 {ID: "listArchivedBoards", Desc: "List the user's closed boards, for restoring or deleting them.", Response: []archivedBoard{}},
	"GET /api/boards/{id}":                     {ID: "getBoard", Desc: "Get a whole board in one call: lists, open cards (summaries), labels, people, teams and the caller's role. Use to see what is on a board; open a card for its details.", Response: boardView{}},
	"PATCH /api/boards/{id}":                   {ID: "updateBoard", Desc: "Rename a board, change its background, show or hide its archive lane, show or hide its card covers, or archive and restore it (editors); changing the visibility, the slug (2 to 10 letters and digits; the old one stays an alias, at most 10; 409 when taken) and the template mark is for the owner only, and making the board public (world) needs a confirmed password from a login session (403 password_required, see confirmPassword); API tokens are exempt.", Body: patchBoardRequest{}, Response: board{}},
	"DELETE /api/boards/{id}":                  {ID: "deleteBoard", Desc: "Delete a board for good with everything on it (owner only). Archive it with updateBoard instead when unsure."},
	"GET /api/boards/{id}/archived":            {ID: "getArchivedContent", Desc: "List the archived lists and cards of a board (cards newest archived first, including those of archived lists), or with kind one page of that kind. Restore with updateCard or updateList, delete for good with deleteCard or deleteList.", Query: []queryParam{{"kind", "string", "cards or lists: one page of that kind; without it everything is returned and the other parameters are ignored."}, {"q", "string", "Only titles that contain this text (case-insensitive)."}, {"limit", "integer", "Page size, 50 by default, at most 200."}, {"before", "string", "The next value of the previous page."}}, Response: archivedPage{}},
	"DELETE /api/boards/{id}/slugs/{slug}":     {ID: "dropBoardSlugAlias", Desc: "Drop an old slug of the board (owner only), which frees it for any board and makes room for another rename. 404 for the current slug and for slugs of other boards."},
	"PUT /api/boards/{id}/star":                {ID: "starBoard", Desc: "Star a board for the user (members only)."},
	"DELETE /api/boards/{id}/star":             {ID: "unstarBoard", Desc: "Remove the user's star from a board."},
	"POST /api/boards/{id}/members":            {ID: "addBoardMember", Desc: "Add a person to a board by user_id or email, with the role editor or viewer (editors only).", Body: memberRequest{}, Required: []string{"role"}, Response: boardMember{}, Status: http.StatusCreated},
	"PATCH /api/boards/{id}/members/{userId}":  {ID: "updateBoardMember", Desc: "Change the role of a board member.", Body: patchBoardMemberRequest{}, Required: []string{"role"}, Response: boardMember{}},
	"DELETE /api/boards/{id}/members/{userId}": {ID: "removeBoardMember", Desc: "Remove a member from a board, or leave it yourself."},
	"POST /api/boards/{id}/teams":              {ID: "addBoardTeam", Desc: "Add a team the caller is in as a member of a board, so all its people get the role editor or viewer.", Body: memberTeamRequest{}, Required: []string{"team_id", "role"}, Response: boardTeam{}, Status: http.StatusCreated},
	"PATCH /api/boards/{id}/teams/{teamId}":    {ID: "updateBoardTeam", Desc: "Change the role of a member team.", Body: patchBoardTeamRequest{}, Required: []string{"role"}, Response: boardTeam{}},
	"DELETE /api/boards/{id}/teams/{teamId}":   {ID: "removeBoardTeam", Desc: "Remove a member team from a board; its people lose access unless they have it another way."},
	"POST /api/boards/{id}/transfer":           {ID: "transferBoard", Desc: "Hand a board to another person (user_id or email) or to a team the caller is in (team_id). Owner only; the caller stays an editor. From a login session it needs a confirmed password (403 password_required, see confirmPassword).", Body: transferBoardRequest{}, Response: board{}},
	"POST /api/boards/{id}/background-image":   {ID: "uploadBoardBackground", Desc: "Upload an image into the photo library of the board's owner and make it the board's background. At most 50 photos per owner.", Upload: true, Response: board{}, Status: http.StatusCreated},
	"GET /api/boards/{id}/background-photos":   {ID: "listBoardBackgroundPhotos", Desc: "List the photo library of the board's owner, newest first (editors of the board). Choose one with updateBoard and the background image:<id>.", Response: []backgroundPhoto{}},
	"GET /api/background-photos/{id}":          {ID: "downloadBackgroundPhoto", Desc: "Download a background photo: readers of a board that uses it, editors of boards of the same owner and the library's managers.", RawContentType: "application/octet-stream"},
	"DELETE /api/background-photos/{id}":       {ID: "deleteBackgroundPhoto", Desc: "Delete a photo from the library: the owning account, or the owners and admins of the owning team. A photo that is the background of a board is refused (409)."},

	// Labels
	"POST /api/boards/{id}/labels": {ID: "createLabel", Desc: "Create a label on a board; put it on cards with addCardLabel.", Body: label{}, Required: []string{"color"}, Response: label{}, Status: http.StatusCreated},
	"PATCH /api/labels/{id}":       {ID: "updateLabel", Desc: "Rename a label or change its colour.", Body: patchLabelRequest{}, Response: label{}},
	"DELETE /api/labels/{id}":      {ID: "deleteLabel", Desc: "Delete a label; it disappears from all cards."},

	// Lists
	"POST /api/boards/{id}/lists":           {ID: "createList", Desc: "Add a list at the end of a board.", Body: createListRequest{}, Required: []string{"title"}, Response: list{}, Status: http.StatusCreated},
	"PATCH /api/lists/{id}":                 {ID: "updateList", Desc: "Rename a list, archive or restore it, or mark it as a Done list (its cards then count as done for blocking links).", Body: patchListRequest{}, Response: list{}},
	"DELETE /api/lists/{id}":                {ID: "deleteList", Desc: "Delete an archived list for good with its cards; a list that is not archived gives 409."},
	"GET /api/lists/{id}/automations":       {ID: "listListAutomations", Desc: "Get the rules of a list in the order they run (rules[]), and the limits that apply when saving one. A rule has actions that run when a card is added to the list (created in it or moved into it from another list), whose rights they run with and whether it is paused. Members only (viewers and up). Rules without actions are left out; a list without rules answers an empty list.", Response: listAutomations{}},
	"POST /api/lists/{id}/automations":      {ID: "createListAutomation", Desc: "Add a rule at the end of the list's rules; the caller becomes the person whose rights it runs with. Editors only, and not for bots (403): a rule is standing behaviour that outlives a token. At least one action, at most the server setting automation_actions_per_rule, at most one move, and at most 3 copies in all rules of the list together; 400 beyond automation_rules_per_list rules. The rules run top to bottom, each rule's actions too; a rule that moves or archives the card ends the run for the rules after it.", Body: saveAutomationRequest{}, Required: []string{"actions"}, Response: automationRule{}, Status: http.StatusCreated},
	"PUT /api/lists/{id}/automations/order": {ID: "orderListAutomations", Desc: "Set the order the rules of a list run in. rule_ids must name all the rules of the list, each once (400 otherwise; rules without actions are deleted first). Editors only. Answers like listListAutomations.", Body: automationOrderRequest{}, Required: []string{"rule_ids"}, Response: listAutomations{}},
	"PUT /api/automations/{id}":             {ID: "setAutomation", Desc: "Replace the actions of a rule; the caller becomes the person whose rights it runs with. Editors only, and not for bots (403). The limits of createListAutomation apply; 404 for a rule that does not exist (any more).", Body: saveAutomationRequest{}, Required: []string{"actions"}, Response: automationRule{}},
	"DELETE /api/automations/{id}":          {ID: "deleteAutomation", Desc: "Remove a rule. Editors only; 404 for a rule that does not exist (any more)."},
	"GET /api/lists/{id}/cleanup":           {ID: "getListCleanup", Desc: "Get the clean-up of a list: cards that have been in the list for N days are archived, with the rights of the person who saved it last (updated_by; created_by saved it first). cleanup is null for a list without one. A clean-up whose owner is deactivated or can no longer edit the board is paused and does not run. Members only (viewers and up).", Response: listCleanupAnswer{}},
	"PUT /api/lists/{id}/cleanup":           {ID: "setListCleanup", Desc: "Set the clean-up of a list (days, 1 to 365), replacing the one it has; the caller becomes the person whose rights it runs with. Editors only, and not for bots (403): a clean-up is standing behaviour that outlives a token. 400 for an archived list. An hourly sweep archives the cards that have been in the list for more than that many days, like a manual archive (they can be restored).", Body: saveListCleanupRequest{}, Required: []string{"days"}, Response: listCleanupAnswer{}},
	"DELETE /api/lists/{id}/cleanup":        {ID: "deleteListCleanup", Desc: "Remove the clean-up of a list. Editors only, bots too; 204 also when the list has none."},
	"GET /api/lists/{id}/cleanup/preview":   {ID: "previewListCleanup", Desc: "Count the open cards of the list that a clean-up of the given days would archive right now. Editors only; a read with no lock, so the number is advice.", Query: []queryParam{{"days", "integer", "1 to 365."}}, Response: listCleanupPreview{}},
	"POST /api/lists/{id}/move":             {ID: "moveList", Desc: "Move a list to a zero-based position among the board's lists.", Body: moveListRequest{}, Required: []string{"index"}, Response: moveResult{}},

	// Cards
	"POST /api/lists/{id}/cards":              {ID: "createCard", Desc: "Add a card at the end of a list.", Body: createCardRequest{}, Required: []string{"title"}, Response: cardDetail{}, Status: http.StatusCreated},
	"GET /api/cards/{id}":                     {ID: "getCard", Desc: "Get a card with its description, labels, members, checklists, the newest comments (comment_count tells how many there are; page back with listComments) and attachments.", Response: cardDetail{}},
	"PATCH /api/cards/{id}":                   {ID: "updateCard", Desc: "Change a card's title, description, dates, cover or archived state; absent fields stay as they are and null clears a nullable one. To change the list or position use moveCard.", Body: patchCardRequest{}, Response: cardDetail{}},
	"DELETE /api/cards/{id}":                  {ID: "deleteCard", Desc: "Delete a card for good. Archive it with updateCard when unsure."},
	"POST /api/cards/{id}/move":               {ID: "moveCard", Desc: "Move a card to another list or position; use to progress work, for example into a Done list. The index is zero-based within the target list.", Body: moveCardRequest{}, Required: []string{"list_id", "index"}, Response: moveResult{}},
	"PUT /api/cards/{id}/labels/{labelId}":    {ID: "addCardLabel", Desc: "Put a board label on a card."},
	"DELETE /api/cards/{id}/labels/{labelId}": {ID: "removeCardLabel", Desc: "Take a label off a card."},
	"PUT /api/cards/{id}/members/{userId}":    {ID: "addCardMember", Desc: "Assign a user to a card."},
	"DELETE /api/cards/{id}/members/{userId}": {ID: "removeCardMember", Desc: "Remove a user from a card."},
	"PUT /api/boards/{id}/watch":              {ID: "watchBoard", Desc: "Watch a board to get notifications about it."},
	"DELETE /api/boards/{id}/watch":           {ID: "unwatchBoard", Desc: "Stop watching a board."},
	"PUT /api/lists/{id}/watch":               {ID: "watchList", Desc: "Watch a list to get notifications about its cards."},
	"DELETE /api/lists/{id}/watch":            {ID: "unwatchList", Desc: "Stop watching a list."},
	"PUT /api/cards/{id}/watch":               {ID: "watchCard", Desc: "Watch a card to get notifications about it."},
	"DELETE /api/cards/{id}/watch":            {ID: "unwatchCard", Desc: "Stop watching a card."},

	// Checklists
	"POST /api/cards/{id}/checklists":  {ID: "createChecklist", Desc: "Add a checklist to a card.", Body: createChecklistRequest{}, Response: checklist{}, Status: http.StatusCreated},
	"PATCH /api/checklists/{id}":       {ID: "updateChecklist", Desc: "Rename a checklist.", Body: patchChecklistRequest{}, Required: []string{"title"}, Response: checklist{}},
	"DELETE /api/checklists/{id}":      {ID: "deleteChecklist", Desc: "Delete a checklist with its items."},
	"POST /api/checklists/{id}/items":  {ID: "createChecklistItem", Desc: "Add an item to the end of a checklist.", Body: createChecklistItemRequest{}, Required: []string{"text"}, Response: checklistItem{}, Status: http.StatusCreated},
	"PATCH /api/checklist-items/{id}":  {ID: "updateChecklistItem", Desc: "Change an item's text or tick it off (done: true).", Body: patchChecklistItemRequest{}, Response: checklistItem{}},
	"DELETE /api/checklist-items/{id}": {ID: "deleteChecklistItem", Desc: "Delete a checklist item."},

	// Comments
	"GET /api/cards/{id}/comments":  {ID: "listComments", Desc: "Read older comments of a card, which getCard shows only the newest page of; page back with before.", Query: []queryParam{{"limit", "integer", "Page size, 50 by default and at most."}, {"before", "string", "Only comments older than this comment id; needs before_at."}, {"before_at", "string", "RFC 3339 created_at of the comment before points to."}}, Response: commentPage{}},
	"GET /api/cards/{id}/activity":  {ID: "listCardActivity", Desc: "Read a card's activity, newest first: its comments together with the recorded changes (moves, due dates, members, attachments, ...; the changes only for those the board's activity setting allows, others get the comments). Page back with before; only=comments leaves the changes out.", Query: []queryParam{{"limit", "integer", "Page size, 50 by default and at most."}, {"before", "string", "Only items older than this item id; needs before_at."}, {"before_at", "string", "RFC 3339 created_at of the item before points to."}, {"only", "string", "comments: only the comments."}}, Response: activityPage{}},
	"GET /api/boards/{id}/activity": {ID: "listBoardActivity", Desc: "Read the recorded changes of a board, newest first, for those the board's activity setting allows (the others get 403). Page back with before.", Query: []queryParam{{"limit", "integer", "Page size, 50 by default and at most."}, {"before", "string", "Only items older than this item id; needs before_at."}, {"before_at", "string", "RFC 3339 created_at of the item before points to."}, {"card", "string", "Only the changes of this card."}}, Response: boardActivityPage{}},
	"POST /api/cards/{id}/comments": {ID: "createComment", Desc: "Comment on a card (Markdown). attachment_ids names drafts the caller uploaded for this card (uploadAttachment with draft=true); they become the comment's files, which are listed in its attachments and deleted with it.", Body: commentRequest{}, Required: []string{"body"}, Response: comment{}, Status: http.StatusCreated},
	"PATCH /api/comments/{id}":      {ID: "updateComment", Desc: "Edit a comment; only its author can. attachment_ids adds drafts as for createComment.", Body: commentRequest{}, Required: []string{"body"}, Response: comment{}},
	"DELETE /api/comments/{id}":     {ID: "deleteComment", Desc: "Delete a comment."},

	// Reactions
	"PUT /api/cards/{id}/reactions/{emoji}":            {ID: "reactToCard", Desc: reactDesc("a card", "comment on it (editors)"), Response: []reactionGroup{}},
	"DELETE /api/cards/{id}/reactions/{emoji}":         {ID: "unreactToCard", Desc: unreactDesc("a card"), Response: []reactionGroup{}},
	"PUT /api/comments/{id}/reactions/{emoji}":         {ID: "reactToComment", Desc: reactDesc("a comment", "comment on its card (editors)"), Response: []reactionGroup{}},
	"DELETE /api/comments/{id}/reactions/{emoji}":      {ID: "unreactToComment", Desc: unreactDesc("a comment"), Response: []reactionGroup{}},
	"PUT /api/chat/messages/{id}/reactions/{emoji}":    {ID: "reactToChatMessage", Desc: reactDesc("a chat message", "write in its channel"), Response: []reactionGroup{}},
	"DELETE /api/chat/messages/{id}/reactions/{emoji}": {ID: "unreactToChatMessage", Desc: unreactDesc("a chat message"), Response: []reactionGroup{}},

	// Attachments
	"POST /api/cards/{id}/attachments": {ID: "uploadAttachment", Desc: "Attach a file to a card (multipart/form-data, part \"file\"). The size limit is a server setting. With draft=true the file is not a card attachment but a draft for the caller's next comment on the card: pass its id in attachment_ids of createComment or updateComment. Unclaimed drafts are deleted after a day, and only their uploader can read them.", Query: []queryParam{{"draft", "boolean", "true: a file for a comment instead of the card."}}, Upload: true, Response: attachment{}, Status: http.StatusCreated},
	"GET /api/attachments/{id}":        {ID: "downloadAttachment", Desc: "Download an attachment's file.", RawContentType: "application/octet-stream"},
	"DELETE /api/attachments/{id}":     {ID: "deleteAttachment", Desc: "Delete an attachment. Any editor can delete a card attachment; a comment's files only the comment's author, a draft only its uploader."},
	"GET /api/cards/{id}/link-preview-image": {
		ID: "getLinkPreviewImage", Desc: "Get the picture (a JPEG) or the site icon (a PNG) of one of the card's link previews, as listed in link_preview and link_previews of the card. Lanes keeps its own copy of these.",
		Query: []queryParam{{"url", "string", "The url of the preview."}, {"kind", "string", "image or favicon."}}, RawContentType: "image/jpeg",
	},
	"POST /api/cards/{id}/dismissed-link-previews":   {ID: "dismissLinkPreview", Desc: "Remove a link preview from a card (editors). The card no longer shows it or fetches it, and the cached copy and its picture are deleted when no other card of the board has the address. Undo with showLinkPreviewsAgain.", Body: dismissLinkPreviewRequest{}, Required: []string{"url"}, Response: cardDetail{}},
	"DELETE /api/cards/{id}/dismissed-link-previews": {ID: "showLinkPreviewsAgain", Desc: "Let a card show link previews of all its addresses again, after some were removed with dismissLinkPreview (editors).", Response: cardDetail{}},

	// Card links
	"GET /api/link-types":         {ID: "listLinkTypes", Desc: "List the link types for cards (blocks, relates to, ...), server-wide and of a board.", Query: []queryParam{{"board_id", "string", "Also the types made for this board."}}, Response: []linkType{}},
	"POST /api/link-types":        {ID: "createLinkType", Desc: "Create a link type for a board. Server-wide types (no board_id) need an instance admin with a login session.", Body: createLinkTypeRequest{}, Required: []string{"outward_name"}, Response: linkType{}, Status: http.StatusCreated},
	"PATCH /api/link-types/{id}":  {ID: "updateLinkType", Desc: "Change the names or behaviour of a link type.", Body: patchLinkTypeRequest{}, Response: linkType{}},
	"DELETE /api/link-types/{id}": {ID: "deleteLinkType", Desc: "Delete a link type; with move_to its links move to another type, otherwise a type in use gives 409.", Query: []queryParam{{"move_to", "string", "Id of the link type that takes over the existing links."}}},
	"GET /api/cards/{id}/links":   {ID: "listCardLinks", Desc: "List the links of a card to other cards; cards the caller cannot read show as hidden.", Response: []cardLink{}},
	"POST /api/cards/{id}/links":  {ID: "createCardLink", Desc: "Link a card to another card with a link type, for example \"blocks\".", Body: createCardLinkRequest{}, Required: []string{"link_type_id", "other_card_id"}, Response: cardLink{}, Status: http.StatusCreated},
	"DELETE /api/card-links/{id}": {ID: "deleteCardLink", Desc: "Remove a link between two cards."},

	// What the user did and holds
	"GET /api/me/files":                  {ID: "listMyFiles", Desc: "List the files the caller uploaded that count against their storage quota (card attachments, comment files, chat files, board photos, unsent drafts), largest or newest first, with the quota numbers. Where the caller can no longer read the place of a file, only the file's own facts are given.", Query: []queryParam{{"sort", "string", "size (largest first, the default) or date (newest first)."}, {"limit", "integer", "Page size, 50 by default and at most 100."}, {"cursor", "string", "The next_cursor of the previous page."}}, Response: myFilesPage{}},
	"DELETE /api/me/files/{source}/{id}": {ID: "deleteMyFile", Desc: "Delete a file the caller uploaded (source attachment, chat_file or background_photo, as the list says), where the list shows can_delete. A card attachment, comment file or chat message file stays as a placeholder with its name and type (is_deleted) and counts for no bytes; an unsent draft and a board photo are removed, and boards that used the photo get the default background."},
	"GET /api/me/files/cleanup":          {ID: "previewFileCleanup", Desc: "Count the caller's files uploaded before the time that the caller may delete, and their bytes: what POST would delete.", Query: []queryParam{{"before", "string", "RFC 3339 time; files uploaded before it."}}, Response: cleanupSummary{}},
	"POST /api/me/files/cleanup":         {ID: "cleanUpFiles", Desc: "Delete up to 200 of the caller's files uploaded before the time that they may delete, oldest first, as deleteMyFile does each; files that cannot be deleted any more are skipped, and photos that a board uses are left out. The answer counts what was deleted and what remains: ask again while remaining is above 0 and count is above 0.", Query: []queryParam{{"before", "string", "RFC 3339 time; files uploaded before it."}}, Response: cleanupResult{}},
	"GET /api/me/activity":               {ID: "listMyActivity", Desc: "Read the recorded changes the user made on boards they can still read, newest first, left out where the board's activity setting hides them from the user. Page back with before.", Query: []queryParam{{"limit", "integer", "Page size, 50 by default and at most."}, {"before", "string", "Only items older than this item id; needs before_at."}, {"before_at", "string", "RFC 3339 created_at of the item before points to."}}, Response: myActivityPage{}},
	"GET /api/me/labels":                 {ID: "listMyLabels", Desc: "List the distinct label names, with a color, of the open boards the user is a member of (the choices of the cards page label filter).", Response: []workspaceLabel{}},
	"GET /api/me/cards":                  {ID: "listMyCards", Desc: "List the open cards of the boards the user is a member of (the workspace table and calendar), those due first, at most 500 (truncated says more matched). Boards the user only reads, archived boards, lists and cards, and boards the user left are not included.", Query: []queryParam{{"scope", "string", "all (default), personal (boards the user owns) or team:<team id>."}, {"assigned", "boolean", "Only cards the user is a member of."}, {"done", "string", "show (default) or hide: hide leaves out done cards (due date completed or in a done list)."}, {"q", "string", "Only cards whose title contains this text, ignoring case (at most 200 characters)."}, {"sort", "string", "due (default, undated last), updated (most recently changed first), title or board."}, {"labels", "string", "A label name; repeat the parameter for several (at most 20). Only cards with a label of any of these names, ignoring case."}, {"due_from", "string", "RFC 3339; only cards due at or after this time."}, {"due_to", "string", "RFC 3339; only cards due before this time."}}, Response: workspaceCardPage{}},

	// Search
	"GET /api/refs/{ref}": {ID: "resolveRef", Desc: "Resolve a board slug (LT, an old slug of the board too) or a card reference (LT-42) to the board and the card, case-insensitively; or a bare card number (42) with board_id. Slugs and numbers resolve only for members of the board (a viewer or more): everybody else, logged out visitors included, gets the same 404 as for a reference that does not exist. A bare number is read like the board itself, so also readers of an instance or world board may use it.", Query: []queryParam{{"board_id", "string", "The board of a bare card number."}}, Response: refTarget{}},
	"GET /api/search":     {ID: "searchCards", Desc: "Find open cards by title or description on the boards the user is a member of. Use to locate a card when its board is unknown. A query like LT-42 (or #LT-42) also finds that card on the boards the user is a member of, and a bare number like 42 the card of that number on the board named by board_id.", Query: []queryParam{{"q", "string", "Text or card reference to look for."}, {"board_id", "string", "Only search this board."}, {"include_public", "boolean", "Also search the instance and world boards the user only reads."}}, Response: []searchResult{}},

	// Personal inbox
	"GET /api/inbox":        {ID: "getInbox", Desc: "List the cards of the caller's personal inbox, a private list that only its owner sees, newest first (the archived ones with archived=true). A person who has not used the inbox gets no ids and no cards, and nothing is made. Bots have no inbox.", Query: []queryParam{{"archived", "boolean", "List the archived cards instead of the open ones."}}, Response: inboxView{}},
	"POST /api/inbox/cards": {ID: "addToInbox", Desc: "Add a card to the caller's personal inbox, which is made on first use. The title is stored as it is (a pasted address too: nothing is fetched). Work on the card with getCard, updateCard, addComment and the checklist routes; the card has no labels, members, links or reactions. Bots have no inbox.", Body: createInboxCardRequest{}, Required: []string{"title"}, Response: cardDetail{}, Status: http.StatusCreated},

	"POST /api/inbox/cards/{id}/move": {ID: "moveInboxCard", Desc: "Move a card out of the caller's personal inbox into a list of a board where the caller is an editor or the owner; the only way a card changes boards. The card keeps its description, checklists, comments, files and history, which everybody who can read the board then sees, and takes the board's next card number. The list's automation runs for it. 409 for an archived card.", Body: moveInboxCardRequest{}, Required: []string{"list_id"}, Response: cardDetail{}},

	// Chat
	"GET /api/chat/channels":                {ID: "listChatChannels", Desc: "List the chat channels the user can read, with unread counts.", Response: []chatChannelListing{}},
	"GET /api/chat/channels/{id}/messages":  {ID: "listChatMessages", Desc: "Read the newest top-level messages of a channel; page back with before.", Query: []queryParam{{"limit", "integer", "Page size."}, {"before", "string", "Only messages older than this message id."}}, Response: messagePage{}},
	"GET /api/chat/channels/{id}/members":   {ID: "listChatMembers", Desc: "List the people who can read a channel, for @mentions.", Response: []chatMember{}},
	"POST /api/chat/channels/{id}/messages": {ID: "postChatMessage", Desc: "Post a message to a channel, or a reply with parent_id. Markdown; mention cards as #card:<id> and people as @user:<id>. file_ids names files the caller uploaded to this channel (uploadChatFile); they become the message's files, and then body may be empty.", Body: chatMessageRequest{}, Response: chatMessage{}, Status: http.StatusCreated},
	"PUT /api/chat/channels/{id}/read":      {ID: "markChatRead", Desc: "Mark a channel as read for the user."},
	"POST /api/chat/channels/{id}/typing":   {ID: "announceChatTyping", Desc: "Tell the channel's other readers that the caller is typing (optionally in the thread of parent_id). Nothing is stored; at most one event per user and channel every 3 seconds goes out, further calls are answered and dropped. Needs write access.", Body: typingRequest{}, Status: http.StatusNoContent},
	"POST /api/chat/channels/{id}/files":    {ID: "uploadChatFile", Desc: "Upload a file for a message of a channel (multipart/form-data, part \"file\"; whoever may post may upload). It is a draft of the caller until a message takes it with file_ids; drafts are deleted after a day and only their uploader can read them. At most 10 unsent files; the size limit and the storage quota are the same as for card attachments.", Upload: true, Response: chatFile{}, Status: http.StatusCreated},
	"GET /api/chat/files/{id}":              {ID: "downloadChatFile", Desc: "Download a file of a chat message; needs read access to the channel, checked on every request.", RawContentType: "application/octet-stream"},
	"DELETE /api/chat/files/{id}":           {ID: "deleteChatFile", Desc: "Delete an unsent file of the caller, or a file of the caller's own message (the message keeps its text; one without text keeps at least one file). With draft=true only an unsent file is deleted, and nothing happens to one that a message has taken.", Query: []queryParam{{"draft", "boolean", "true: delete only an unsent file."}}},
	"GET /api/chat/messages/{id}":           {ID: "getChatMessage", Desc: "Get one chat message.", Response: chatMessage{}},
	"GET /api/chat/messages/{id}/replies":   {ID: "listChatReplies", Desc: "Read the newest replies in a message's thread; page back with before.", Query: []queryParam{{"limit", "integer", "Page size."}, {"before", "string", "Only replies older than this reply id."}}, Response: messagePage{}},
	"PATCH /api/chat/messages/{id}":         {ID: "updateChatMessage", Desc: "Edit a chat message; only its author can. file_ids adds uploaded files to it (removing one is deleteChatFile); body may be empty when the message has files.", Body: chatMessageRequest{}, Response: chatMessage{}},
	"DELETE /api/chat/messages/{id}":        {ID: "deleteChatMessage", Desc: "Delete a chat message."},

	// Notifications
	"GET /api/notifications":              {ID: "listNotifications", Desc: "List the user's notifications, newest first: everything that concerns them and can raise a desktop notification. Chat messages appear when the user turned on \"chat messages in my channels\"; notifications older than 90 days are deleted.", Query: []queryParam{{"limit", "integer", "Page size."}, {"before", "integer", "Only notifications older than this id."}, {"unread", "boolean", "Only unread ones."}, {"reason", "string", "Only this reason: mention, added, due, chat or watching."}}, Response: notificationPage{}},
	"GET /api/notifications/unread-count": {ID: "getUnreadNotificationCount", Desc: "Count the unread notifications.", Response: unreadCountResponse{}},
	"POST /api/notifications/{id}/read":   {ID: "markNotificationRead", Desc: "Mark one notification as read."},
	"POST /api/notifications/read-all":    {ID: "markAllNotificationsRead", Desc: "Mark all notifications as read."},

	// Trello import
	"POST /api/import/trello/preview": {ID: "previewTrelloImport", Desc: "Read a Trello board JSON export (multipart part \"file\") and report what an import would create, with Lanes users that might match the Trello members.", Upload: true, Response: trelloPreview{}},
	"POST /api/import/trello":         {ID: "importTrello", Desc: "Import a Trello board JSON export (multipart part \"file\") as a new board owned by the user. Returns the new board and the import warnings.", Upload: true, Response: trelloImportResult{}, Status: http.StatusCreated},

	"GET /api/import/trello/account":              {ID: "getTrelloConnection", Desc: "Tell whether the user's Trello account is connected for importing, and the instance's Trello API key.", Response: trelloAccountStatus{}},
	"POST /api/import/trello/connect-state":       {ID: "createTrelloConnectState", Desc: "Get the one-time state to send to Trello's authorize page before connecting an account.", Response: connectStateResponse{}},
	"PUT /api/import/trello/connection":           {ID: "connectTrello", Desc: "Connect a Trello account with the token that Trello's authorize page returned; it is kept encrypted for an hour.", Body: connectTrelloRequest{}, Required: []string{"token"}, Response: trelloAccountStatus{}},
	"DELETE /api/import/trello/connection":        {ID: "disconnectTrello", Desc: "Forget the connected Trello token."},
	"GET /api/import/trello/boards":               {ID: "listTrelloBoards", Desc: "List the Trello boards of the connected account that can be imported.", Response: trelloBoardListing{}},
	"POST /api/import/trello/members":             {ID: "previewTrelloMembers", Desc: "List the people on the chosen Trello boards, once each, with Lanes users that might be them.", Body: previewTrelloMembersRequest{}, Required: []string{"board_ids"}, Response: []trelloMemberPreview{}},
	"POST /api/import/trello/imports":             {ID: "startTrelloImport", Desc: "Queue the import of the chosen Trello boards with a member mapping; poll the import for progress.", Body: startTrelloImportRequest{}, Required: []string{"boards"}, Response: trelloImportView{}, Status: http.StatusAccepted},
	"GET /api/import/trello/imports/latest":       {ID: "getLatestTrelloImport", Desc: "Get the user's most recent Trello import, or null when there is none.", Response: &trelloImportView{}},
	"GET /api/import/trello/imports/{id}":         {ID: "getTrelloImport", Desc: "Get the progress of a Trello import.", Response: trelloImportView{}},
	"POST /api/import/trello/imports/{id}/cancel": {ID: "cancelTrelloImport", Desc: "Cancel a running Trello import; boards already written stay.", Response: trelloImportView{}},

	// Misc
	"GET /api/healthz":      {ID: "getHealth", Desc: "Check that the server and its database are up.", Response: statusResponse{}},
	"GET /api/openapi.json": {ID: "getOpenApi", Desc: "Get this OpenAPI 3.1 description; served without a login.", RawContentType: "application/json"},
}

// reactDesc and unreactDesc describe the reaction routes, which differ only in the item and in who may react.
func reactDesc(item, right string) string {
	return "React to " + item + " with an emoji, as the caller (one reaction per person and emoji; doing it twice changes nothing). Needs the right to " + right + ". The emoji is one emoji of the Unicode list, percent-encoded in the path; at most 20 different ones per item. Answers with all reactions of the item (count and mine for everybody, the first 10 people by name). Nobody is notified."
}

func unreactDesc(item string) string {
	return "Take the caller's reaction with this emoji back from " + item + " (nothing happens if there is none). Needs the same right as reacting. Answers with all reactions of the item."
}
