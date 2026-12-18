package api

import "time"

// limits are the brakes on the routes anyone can reach and on password hashing. They live in
// memory (a restart resets them, fine for one server process) and are a struct so that tests
// can shrink them for one server instead of changing globals. The avatar and link preview limits
// are still constants of their own files.
type limits struct {
	// LoginFailuresPerAccount and LoginFailuresPerAddress are the failed logins allowed within
	// LoginWindow for one account (by email, existing or not) and for one client address.
	LoginFailuresPerAccount, LoginFailuresPerAddress int
	LoginWindow                                      time.Duration
	// LoginUnknownEmailKeys is how many emails without an account the login limit tracks at once;
	// beyond that, new ones go uncounted. Accounts have no such bound.
	LoginUnknownEmailKeys int
	// TwoFactorStartsPerAccount and TwoFactorStartsPerAddress are the second login steps one
	// account and one client address may start within LoginWindow, whatever becomes of them.
	TwoFactorStartsPerAccount, TwoFactorStartsPerAddress int
	// TwoFactorWrongPerAccount and TwoFactorWrongPerAddress are the wrong second-step codes
	// allowed within LoginWindow, and TwoFactorWrongPerAccountDay the wrong codes of an account in
	// 24 hours. Recovery codes count with the others.
	TwoFactorWrongPerAccount, TwoFactorWrongPerAddress, TwoFactorWrongPerAccountDay int
	// RegistrationsPerAddress is how many sign-ups one client address may try per hour.
	RegistrationsPerAddress int
	// HashSlots bounds the bcrypt hashes and compares that run at once, so that a burst of
	// logins cannot pin every CPU. A request waits HashSlotWait for a slot, then gets a 503.
	HashSlots    int
	HashSlotWait time.Duration
	// AnonymousReadsPerAddressPerMinute is how many requests for world boards (and avatars of
	// their people) one address may make without logging in: far more than a person opening
	// boards needs (a board view, its cards and covers), little enough to stop a crawler from
	// walking the instance.
	AnonymousReadsPerAddressPerMinute int
	// AnonymousBoardReadSlots bounds the board views (tens of MB of JSON for a worst-case world
	// board) that logged-out visitors have running at once, over all addresses, which the
	// per-address limit does not bound. A visitor waits AnonymousBoardReadWait for a slot, then
	// gets a 503. Logged-in readers are not gated. The slot is held until the view is sent, and
	// AnonymousBoardSendTimeout is the absolute deadline for sending it, so a client that
	// stops reading frees its slot and the buffered view.
	AnonymousBoardReadSlots   int
	AnonymousBoardReadWait    time.Duration
	AnonymousBoardSendTimeout time.Duration
	// BodyReadTimeout is how long a client has to send the whole body of an ordinary request, and
	// UploadReadTimeout the same for the routes that take files. The clock starts when the
	// handler does and ends when the body is read; response streams are not affected.
	BodyReadTimeout, UploadReadTimeout time.Duration
	// AvatarUploadTimeout is how long a client has to send a whole profile picture; shorter than
	// UploadReadTimeout, since a stalled sender would otherwise hold a decoding slot.
	AvatarUploadTimeout time.Duration
	// FileImportSlots Trello export files (imports and previews) are handled at once, and up to
	// FileImportQueue more wait FileImportWait for a place; a user has one at a time, starts at
	// most FileImportsPerUserPerHour, and each must finish within FileImportDeadline.
	FileImportSlots, FileImportQueue int
	FileImportWait                   time.Duration
	FileImportsPerUserPerHour        int
	FileImportDeadline               time.Duration
	// The copies of template boards are gated like the file imports: BoardCopySlots at once, up to
	// BoardCopyQueue more wait BoardCopyWait, a user has one at a time and starts at most
	// BoardCopiesPerUserPerHour, and each must finish within BoardCopyDeadline.
	BoardCopySlots, BoardCopyQueue int
	BoardCopyWait                  time.Duration
	BoardCopiesPerUserPerHour      int
	BoardCopyDeadline              time.Duration
	// The personal data export streams a person's data from one snapshot: ExportSlots at once, up to
	// ExportQueue more wait ExportWait, a user has one at a time and starts at most ExportPerHour.
	// A section is cut at ExportRowCap rows (ExportAuditRowCap for the audit log), the file fails at
	// ExportMaxBytes, the queries have ExportTimeout and the whole response ExportWriteTimeout, so
	// a slow reader cannot hold a slot.
	ExportSlots, ExportQueue          int
	ExportWait                        time.Duration
	ExportPerHour                     int
	ExportRowCap, ExportAuditRowCap   int
	ExportMaxBytes                    int64
	ExportTimeout, ExportWriteTimeout time.Duration
	// CardCopiesPerUserPerHour bounds the cards a user makes from template cards.
	CardCopiesPerUserPerHour int
	// SlugRenamesPerUserPerHour bounds the board slugs a user tries to take: whether a slug is
	// taken is only answered on submit, so this keeps the slug space from being probed.
	SlugRenamesPerUserPerHour int
	// TypingInterval is how often one user's typing in one place (a channel or one of its threads) is announced; the requests in
	// between are answered and dropped.
	TypingInterval time.Duration
}

func defaultLimits() limits {
	return limits{
		LoginFailuresPerAccount:           10,
		LoginFailuresPerAddress:           30,
		LoginWindow:                       15 * time.Minute,
		LoginUnknownEmailKeys:             rateLimiterMaxKeys,
		TwoFactorStartsPerAccount:         10,
		TwoFactorStartsPerAddress:         30,
		TwoFactorWrongPerAccount:          10,
		TwoFactorWrongPerAddress:          30,
		TwoFactorWrongPerAccountDay:       50,
		RegistrationsPerAddress:           10,
		HashSlots:                         4,
		HashSlotWait:                      2 * time.Second,
		AnonymousReadsPerAddressPerMinute: 600,
		AnonymousBoardReadSlots:           4,
		AnonymousBoardReadWait:            2 * time.Second,
		AnonymousBoardSendTimeout:         30 * time.Second,
		BodyReadTimeout:                   30 * time.Second,
		UploadReadTimeout:                 10 * time.Minute,
		AvatarUploadTimeout:               30 * time.Second,
		FileImportSlots:                   2,
		FileImportQueue:                   8,
		FileImportWait:                    30 * time.Second,
		FileImportsPerUserPerHour:         30,
		FileImportDeadline:                5 * time.Minute,
		BoardCopySlots:                    2,
		BoardCopyQueue:                    4,
		BoardCopyWait:                     10 * time.Second,
		BoardCopiesPerUserPerHour:         20,
		BoardCopyDeadline:                 time.Minute,
		ExportSlots:                       2,
		ExportQueue:                       4,
		ExportWait:                        10 * time.Second,
		ExportPerHour:                     3,
		ExportRowCap:                      100_000,
		ExportAuditRowCap:                 5_000,
		ExportMaxBytes:                    64 << 20,
		ExportTimeout:                     time.Minute,
		ExportWriteTimeout:                2 * time.Minute,
		CardCopiesPerUserPerHour:          200,
		SlugRenamesPerUserPerHour:         30,
		TypingInterval:                    3 * time.Second,
	}
}
