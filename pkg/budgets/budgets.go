// Package budgets holds the size budgets of the content users store: how long a text may be and
// how many parts a board or card may have. The API enforces them on every create and update,
// the Trello import cuts to them, and the database checks the text lengths (migration 00037).
// Together they bound what a single board read has to materialise; see docs/design.md, "Content
// limits".
package budgets

const (
	// TitleChars is the longest title or name (board, list, card, label, checklist, item, team),
	// in characters.
	TitleChars = 512
	// TextChars is the longest description, comment or chat message, in characters.
	TextChars = 64 << 10
)

// Counts says how many parts a board or card may have. A struct, not constants, so that tests
// can shrink them for one server.
type Counts struct {
	// OpenCardsPerBoard counts the cards a board view shows (not archived, in a list that is
	// not archived). It is also Trello's own limit per board; archived cards are not counted
	// because they are only read in pages.
	OpenCardsPerBoard int
	// ListsPerBoard and LabelsPerBoard count archived lists too.
	ListsPerBoard, LabelsPerBoard int

	// LabelsPerCard and MembersPerCard bound the id lists of every card of a board view.
	LabelsPerCard, MembersPerCard int
	ChecklistsPerCard             int
	// ChecklistItemsPerCard counts the items of all checklists of the card.
	ChecklistItemsPerCard int
	AttachmentsPerCard    int

	// AutomationActionsPerList bounds the actions of a list's automation, and
	// AutomationCopiesPerList the copy actions among them: one arrival makes at most that many
	// cards. See "List automation" in docs/design.md.
	AutomationActionsPerList, AutomationCopiesPerList int

	// TemplateRows and TemplateTextBytes bound what one copy of a template board writes: the open
	// cards, their checklists, checklist items and label links (rows), and the bytes of their
	// titles, descriptions and items (text). The counts above would allow 5,000 cards with
	// 64K descriptions and 1,000 items each; a copy of that is refused.
	TemplateRows      int
	TemplateTextBytes int
}

// Default returns the budgets of a real server.
func Default() Counts {
	return Counts{
		OpenCardsPerBoard:     5_000,
		ListsPerBoard:         1_000,
		LabelsPerBoard:        1_000,
		LabelsPerCard:         50,
		MembersPerCard:        100,
		ChecklistsPerCard:     50,
		ChecklistItemsPerCard: 1_000,
		AttachmentsPerCard:    100,

		AutomationActionsPerList: 10,
		AutomationCopiesPerList:  3,
		TemplateRows:             25_000,
		TemplateTextBytes:        16 << 20,
	}
}
