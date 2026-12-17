package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/trello"
	"github.com/gentoomaniac/lanes/pkg/trelloimport"
)

const (
	// maxSuggestionsPerMember bounds the Lanes users offered for one Trello member.
	maxSuggestionsPerMember = 3
	// maxSuggestionCandidates bounds the users the suggestion query returns for all members.
	maxSuggestionCandidates = 5000
	// maxMatchNameRunes cuts the names of the export used to look up users.
	maxMatchNameRunes = 128
)

func (s *Server) registerTrelloImportRoutes() {
	s.routeUploadUpTo("POST /api/import/trello/preview", peopleOnly(s.previewTrelloImport), trelloimport.MaxExportBytes)
	s.routeUploadUpTo("POST /api/import/trello", peopleOnly(s.importTrello), trelloimport.MaxExportBytes)
}

type trelloMemberPreview struct {
	ID          string          `json:"id"`
	FullName    string          `json:"full_name"`
	Username    string          `json:"username"`
	Suggestions []suggestedUser `json:"suggestions"`
}

type trelloPreview struct {
	BoardName string                `json:"board_name"`
	IsPublic  bool                  `json:"is_public"`
	Summary   trelloimport.Summary  `json:"summary"`
	Members   []trelloMemberPreview `json:"members"`
	Warnings  []string              `json:"warnings"`
}

// trelloImportOptions is the "options" field of the import request. A Trello member mapped to
// null (or left out) is not imported as a person.
type trelloImportOptions struct {
	// OwnerTeamID is the team that owns the board; null makes the importer the owner.
	OwnerTeamID *string `json:"owner_team_id"`
	// Mapping maps Trello member ids to Lanes user ids.
	Mapping map[string]*string `json:"mapping"`
	// Visibility is members (the default), instance or world; Trello's own visibility is not
	// carried over.
	Visibility string `json:"visibility"`
}

// previewTrelloImport parses the uploaded export and reports what an import would create,
// with Lanes users that might be the Trello members.
func (s *Server) previewTrelloImport(w http.ResponseWriter, r *http.Request, me *user) error {
	r, leave, err := s.admitFileImport(w, r, me)
	if err != nil {
		return err
	}
	defer leave()
	export, _, err := readTrelloUpload(r)
	if err != nil {
		return err
	}
	plan := trelloimport.BuildPlan(export, nil, me.ID)
	preview := trelloPreview{
		BoardName: plan.Title,
		IsPublic:  export.Prefs.PermissionLevel == "public",
		Summary:   plan.Summary(),
		Members:   []trelloMemberPreview{},
		Warnings:  append([]string{}, plan.Warnings...),
	}
	suggestions, err := s.suggestUsers(r, export.Members)
	if err != nil {
		return err
	}
	for _, member := range export.Members {
		preview.Members = append(preview.Members, trelloMemberPreview{
			ID: member.ID, FullName: member.FullName, Username: member.Username,
			Suggestions: append([]suggestedUser{}, suggestions[member.ID]...),
		})
	}
	writeJSON(w, http.StatusOK, preview)
	return nil
}

// suggestedUser is what the preview shows of a possible match: no email, no admin flag.
type suggestedUser struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
}

// suggestUsers finds, in one query for all members, users whose name is the Trello full name
// or username, or whose email starts with the username. Trello exports carry no email addresses.
// Members are indexed by their normalised names, so a candidate costs one lookup, and the
// loop ends as soon as every member has maxSuggestionsPerMember suggestions.
func (s *Server) suggestUsers(r *http.Request, members []trelloimport.Member) (map[string][]suggestedUser, error) {
	membersByName := make(map[string][]int)     // lowercase full name or username -> member positions
	membersByUsername := make(map[string][]int) // lowercase username -> member positions
	for position, member := range members {
		fullName, username := matchKey(member.FullName), matchKey(member.Username)
		if fullName != "" {
			membersByName[fullName] = append(membersByName[fullName], position)
		}
		if username != "" {
			membersByName[username] = append(membersByName[username], position)
			membersByUsername[username] = append(membersByUsername[username], position)
		}
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT id, name, avatar_color, `+avatarURLColumn("")+`, lower(name), lower(split_part(email, '@', 1)) FROM users
		 WHERE NOT is_bot AND (lower(name) = ANY($1) OR lower(split_part(email, '@', 1)) = ANY($2))
		 ORDER BY lower(name), id LIMIT $3`,
		slices.Collect(maps.Keys(membersByName)), slices.Collect(maps.Keys(membersByUsername)), maxSuggestionCandidates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	found := make([][]suggestedUser, len(members))
	membersWithRoom := len(members)
	suggest := func(position int, candidate suggestedUser) {
		suggested := found[position]
		isNew := len(suggested) == 0 || suggested[len(suggested)-1].ID != candidate.ID // matched by name and by email
		if len(suggested) < maxSuggestionsPerMember && isNew {
			found[position] = append(suggested, candidate)
			if len(found[position]) == maxSuggestionsPerMember {
				membersWithRoom--
			}
		}
	}
	for membersWithRoom > 0 && rows.Next() {
		var candidate suggestedUser
		var lowerName, emailName string
		if err := rows.Scan(&candidate.ID, &candidate.Name, &candidate.AvatarColor, &candidate.AvatarURL, &lowerName, &emailName); err != nil {
			return nil, err
		}
		for _, position := range membersByName[lowerName] {
			suggest(position, candidate)
		}
		for _, position := range membersByUsername[emailName] {
			suggest(position, candidate)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	suggestions := make(map[string][]suggestedUser, len(members))
	for position, member := range members {
		suggestions[member.ID] = found[position]
	}
	return suggestions, nil
}

// matchKey is a name as compared with the users' names: trimmed, lowercase and cut to
// maxMatchNameRunes so that a huge name in an export costs nothing.
func matchKey(name string) string {
	runes := []rune(strings.TrimSpace(name[:min(len(name), 4*maxMatchNameRunes)])) // 4 bytes per rune at most
	return strings.ToLower(string(runes[:min(len(runes), maxMatchNameRunes)]))
}

// importTrello creates a board from the uploaded export. For a team board the importer needs
// the same role as for creating one (team member). Mapped users must exist; for a team board
// they must also be team members, for a personal board anybody is fine: they become board
// members, which is how a personal board is shared.
func (s *Server) importTrello(w http.ResponseWriter, r *http.Request, me *user) error {
	r, leave, err := s.admitFileImport(w, r, me)
	if err != nil {
		return err
	}
	defer leave()
	export, rawOptions, err := readTrelloUpload(r)
	if err != nil {
		return err
	}
	var options trelloImportOptions
	if rawOptions != nil {
		if err := json.Unmarshal(rawOptions, &options); err != nil {
			return badRequest("invalid options: " + err.Error())
		}
	}
	if options.OwnerTeamID != nil {
		teamID, err := parseID(*options.OwnerTeamID)
		if err != nil {
			return err
		}
		options.OwnerTeamID = &teamID
	}
	if options.Visibility == "" {
		options.Visibility = visibilityMembers
	}
	if err := checkVisibility(options.Visibility); err != nil {
		return err
	}
	mapping, mappedUserIDs, err := parseTrelloMapping(options)
	if err != nil {
		return err
	}

	files, backgroundWarning := s.downloadPublicBackground(r.Context(), export)
	plan := trelloimport.BuildPlanWithFiles(export, mapping, me.ID, files)
	if backgroundWarning != "" {
		plan.Warnings = append(plan.Warnings, backgroundWarning)
	}
	target := s.importTarget(me.ID, options.OwnerTeamID, options.Visibility, plan.Title)
	var imported board
	err = s.inTxPlanned(r.Context(), importPlan(me.ID, mappedUserIDs, options.OwnerTeamID), func(tx pgx.Tx) error {
		if err := checkImportAccess(r.Context(), tx, me.ID, options.OwnerTeamID, mappedUserIDs); err != nil {
			return err
		}
		if err := trelloimport.Import(r.Context(), tx, plan, target); err != nil {
			return err
		}
		if imported, err = s.loadBoard(r.Context(), tx, me.ID, plan.BoardID); err != nil {
			return err
		}
		if err := emitOverviewHints(r.Context(), tx, eventOverviewChanged, importedBoardAudience(me.ID, options.OwnerTeamID, plan.BoardMemberIDs)); err != nil {
			return err
		}
		if options.OwnerTeamID != nil || len(plan.BoardMemberIDs) > 0 {
			return notifyChannelsChanged(r, tx, "")
		}
		return notifyChannelsChanged(r, tx, me.ID)
	})
	if err != nil {
		s.removeFiles(context.WithoutCancel(r.Context()), fileKeys(files))
		return err
	}

	writeJSON(w, http.StatusCreated, trelloImportResult{Board: imported, Warnings: append([]string{}, plan.Warnings...)})
	return nil
}

// trelloImportResult is the answer to a file import: the new board and the notes the page shows.
type trelloImportResult struct {
	Board    board    `json:"board"`
	Warnings []string `json:"warnings"`
}

// photoDownloadTimeout bounds the download of a photo during the file import, which has no job
// to cancel it.
const photoDownloadTimeout = 2 * time.Minute

// downloadPublicBackground fetches the board's photo background for the file import. Photos
// are public, so no Trello credentials are needed; the client only fetches from the photo
// hosts. A photo that cannot be fetched is left out and the second result is the warning.
func (s *Server) downloadPublicBackground(ctx context.Context, export *trelloimport.Export) (map[string]trelloimport.StoredFile, string) {
	files := map[string]trelloimport.StoredFile{}
	photoURL := export.BackgroundPhotoURL()
	if photoURL == "" {
		return files, ""
	}
	ctx, cancel := context.WithTimeout(ctx, photoDownloadTimeout)
	defer cancel()
	file, err := s.fetchPhoto(ctx, photoURL)
	if err != nil {
		log.Warn().Err(err).Msg("download a Trello background photo")
		return files, photoWarning(export.Name)
	}
	files[trelloimport.BackgroundFileKey] = file
	return files, ""
}

func (s *Server) fetchPhoto(ctx context.Context, photoURL string) (trelloimport.StoredFile, error) {
	maxBytes, err := s.maxUploadBytes(ctx, s.db)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	client, err := trello.New(s.trelloBaseURL(), "", "")
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	body, err := client.DownloadPhoto(ctx, photoURL, maxBytes)
	if err != nil {
		return trelloimport.StoredFile{}, err
	}
	defer body.Close()
	var bytesRead int64
	return s.storeDownload(ctx, body, "background", maxBytes, &bytesRead, isPhotoType)
}

// importTarget is where an imported board goes: the one place that turns the choice "personal or
// a team" and a visibility into an owner, for the file import and the account import alike. Each
// imported board spends one attempt of the slug budget, like a board create, since the slug its
// title suggests shows whether that one is taken; over it the board gets a random slug.
func (s *Server) importTarget(createdBy string, teamID *string, visibility, title string) trelloimport.Target {
	slugTitle := title
	if !s.slugRenames.allow(createdBy, 1) {
		slugTitle = randomSlugTitle()
	}
	return trelloimport.Target{CreatedBy: createdBy, OwnerTeamID: teamID, Visibility: visibility, SlugTitle: slugTitle}
}

// parseTrelloMapping returns the Trello member id to Lanes user id mapping without the skipped
// members, and the distinct mapped user ids.
func parseTrelloMapping(options trelloImportOptions) (mapping map[string]string, userIDs []string, err error) {
	mapping = make(map[string]string)
	for trelloID, userID := range options.Mapping {
		if userID == nil || *userID == "" {
			continue
		}
		parsed, err := parseID(*userID)
		if err != nil {
			return nil, nil, badRequest("mapped user id is not valid: " + *userID)
		}
		mapping[trelloID] = parsed
		if !slices.Contains(userIDs, parsed) {
			userIDs = append(userIDs, parsed)
		}
	}
	return mapping, userIDs, nil
}

// importPlan locks the importer and the mapped users FOR KEY SHARE, which the rows of the import
// reference, and the team that the board goes to.
func importPlan(importerID string, mappedUserIDs []string, teamID *string) txPlan {
	plan := txPlan{Users: rowLocks{}, Teams: rowLocks{}}
	for _, id := range append([]string{importerID}, mappedUserIDs...) {
		plan.Users.raise(id, lockKeyShare)
	}
	if teamID != nil {
		plan.Teams.raise(*teamID, lockShare)
	}
	return plan
}

// checkImportAccess runs in the import transaction, so that the rights it checks still hold
// when the board is written. For a team board it checks, under the team lock that importPlan
// holds (membership changes take it exclusively), that the importer and every mapped user are
// members; for a personal board it checks that the mapped users exist.
func checkImportAccess(ctx context.Context, tx pgx.Tx, importerID string, teamID *string, mappedUserIDs []string) error {
	if err := requireActiveImporter(ctx, tx, importerID); err != nil {
		return err
	}
	if teamID == nil {
		var existing int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE id = ANY($1::uuid[]) AND NOT is_bot`, mappedUserIDs).Scan(&existing)
		if err != nil {
			return err
		}
		if existing != len(mappedUserIDs) {
			return badRequest("a mapped user does not exist")
		}
		return nil
	}

	var isMember bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2)`,
		*teamID, importerID).Scan(&isMember)
	if err != nil {
		return err
	}
	if !isMember {
		return errNotFound
	}
	var inTeam int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM team_members tm JOIN users u ON u.id = tm.user_id
		 WHERE tm.team_id = $1 AND tm.user_id = ANY($2::uuid[]) AND NOT u.is_bot`,
		*teamID, mappedUserIDs).Scan(&inTeam)
	if err != nil {
		return err
	}
	if inTeam != len(mappedUserIDs) {
		return badRequest("mapped users must be members of the team")
	}
	return nil
}

// readTrelloUpload reads the multipart form: the Trello export in the "file" part and, for the
// import itself, the JSON "options" part (nil when absent). It streams the parts, so a large
// export is never written to disk.
func readTrelloUpload(r *http.Request) (*trelloimport.Export, []byte, error) {
	form, err := r.MultipartReader()
	if err != nil {
		return nil, nil, badRequest("expected a multipart form with the export in the field \"file\"")
	}
	var export *trelloimport.Export
	var options []byte
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, trelloUploadError(err)
		}
		switch part.FormName() {
		case "file":
			if export, err = trelloimport.Parse(part); err != nil {
				return nil, nil, trelloUploadError(err)
			}
		case "options":
			if options, err = io.ReadAll(io.LimitReader(part, maxBodyBytes)); err != nil {
				return nil, nil, trelloUploadError(err)
			}
		}
	}
	if export == nil {
		return nil, nil, badRequest("the export is missing: send it in the field \"file\"")
	}
	return export, options, nil
}

// trelloUploadError turns a failed read into a client error: the request body hit its limit, or
// the export is not valid.
func trelloUploadError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return newError(http.StatusRequestEntityTooLarge, "the upload is too large")
	}
	return badRequest(err.Error())
}
