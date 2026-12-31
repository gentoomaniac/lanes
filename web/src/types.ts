import type { BotInfo } from "./components/Avatar";
import type { BotOwnerKind } from "./components/BotBadge";
// Shapes of the JSON API, see docs/design.md ("API details").

export type Theme = "system" | "light" | "dark";
/** Who besides its members may read a board: nobody, every account of the instance, anybody. */
export type Visibility = "members" | "instance" | "world";
/** What a person may do on a board; "reader" reads an instance or world board without being a member. */
export type BoardRole = "owner" | "editor" | "viewer" | "reader";
/** The roles a member is added with. */
export type MemberRole = "editor" | "viewer";
export type TeamRole = "owner" | "admin" | "member";

export interface User {
  id: string;
  email: string;
  name: string;
  avatar_color: string;
  avatar_url: string | null;
  theme: Theme;
  /** The user's own colour theme string; empty follows the instance default. */
  color_theme: string;
  /** A board's own colour theme replaces the user's while its page is open. */
  use_board_themes: boolean;
  /** Off: boards show the plain page background instead of their colour or photo. */
  show_board_backgrounds: boolean;
  /** The user wants link previews on cards; false hides them (and their pictures are not requested). */
  show_link_previews: boolean;
  /** The layout of the table on the cards page. */
  cards_table: "standard" | "compact";
  is_admin: boolean;
  /** Only for the signed-in user: their admin right comes from a group of the sign-in provider, so the server leaves what outlasts the group to local admins. */
  is_admin_via_sso?: boolean;
  /** A bot account: it only exists for API tokens and cannot log in. */
  is_bot: boolean;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
  /** For a bot found by the user search, the person or team that owns it. */
  bot_owner?: string;
  bot_owner_kind?: BotOwnerKind;
  created_at: string;
  /** Set until the user replaces a password an admin chose; the server blocks everything else. */
  must_change_password: boolean;
  /** How many open cards the personal inbox holds, for the badge of its link; only `GET /api/me` has it, the inbox page keeps it current. */
  inbox_count?: number;
}

/** What `GET /api/me` returns: the user with their storage usage. */
export interface Me extends User {
  storage_used_bytes: number;
  /** The quota in MiB that applies to the user; 0 is unlimited. */
  storage_limit_mb: number;
}

/** Someone shown as an avatar: board member, team member or card member. */
export interface Person {
  user_id: string;
  name: string;
  email?: string;
  avatar_color: string;
  avatar_url: string | null;
  is_bot?: boolean;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
  /** For a bot, the person or team that owns it. */
  bot_owner?: string;
  bot_owner_kind?: BotOwnerKind;
}

export interface BoardMember extends Person {
  /** The effective role, whatever the sources. */
  role: "owner" | MemberRole;
  /** "owner" is the owning account, "board" an explicit row, "team" comes through a team and is managed there. */
  source: "owner" | "board" | "team";
  /** The role of the explicit row, which a team may outdo: then it differs from `role`. */
  explicit_role: MemberRole | null;
}

/** A team that owns a board or is a member of it. */
export interface BoardTeam {
  team_id: string;
  name: string;
  role: MemberRole;
  source: "owner" | "board";
}

export interface TeamMember extends Person {
  role: TeamRole;
  /** The groups of the person's sign-in gave the membership. */
  via_sso: boolean;
}

export interface Team {
  id: string;
  name: string;
  description: string;
  created_at: string;
  my_role: TeamRole;
  members?: TeamMember[];
}

export interface Board {
  id: string;
  title: string;
  /** The board's short name, the LT of LT-42. */
  slug: string;
  /** Exactly one of the two owner fields is set. */
  owner_user_id: string | null;
  owner_team_id: string | null;
  /** Null once the account that made the board is gone. */
  created_by: string | null;
  visibility: Visibility;
  background: string;
  /** The board's own colour theme string; empty for none, people keep their own. */
  color_theme: string;
  archived: boolean;
  /** New boards can be made as copies of this board. */
  is_template: boolean;
  /** The board shows its archived cards and lists as a last lane. */
  show_archive_lane: boolean;
  /** The board's cards show their cover image and colour. */
  show_covers: boolean;
  /** The board's cards get link previews. */
  link_previews_enabled: boolean;
  /** Who sees the board's recorded changes besides the owner, who always does. */
  activity_visibility: ActivityVisibility;
  created_at: string;
  starred: boolean;
}

export interface ActivityVisibility {
  editors: boolean;
  viewers: boolean;
  /** People who read an instance or world board without being a member, logged in or not. */
  readers: boolean;
}

/** A closed board; editors can restore it, only its owner can delete it. */
export interface ArchivedBoard extends Board {
  my_role: BoardRole;
}

export interface BoardGroups {
  personal: Board[];
  teams: { team: Team; boards: Board[] }[];
  shared: Board[];
  starred: Board[];
  /** The boards the user opened last, newest first. */
  recent: Board[];
  /** Boards marked as templates; they are not repeated in the other groups. */
  templates: Board[];
}

export interface Label {
  id: string;
  name: string;
  color: string;
}

export interface List {
  id: string;
  title: string;
  position: number;
  archived: boolean;
  /** A "Done list": its cards count as done for blocking. */
  is_done: boolean;
  watching: boolean;
  /** A card added to the list runs a stored rule. Missing on boards that an earlier build saved for offline reading. */
  has_automation?: boolean;
  /** The rule does not run because the person whose rights it runs with is deactivated or no editor any more. */
  automation_paused?: boolean;
  /** Cards that have been in the list for more than this many days are archived; null or missing: no clean-up. */
  cleanup_days?: number | null;
  /** The clean-up does not run because the person whose rights it runs with is deactivated or no editor any more. */
  cleanup_paused?: boolean;
}

/** The person who saved a rule or a clean-up. */
export interface AutomationPerson {
  id: string;
  name: string;
  avatar_color: string;
  avatar_url: string | null;
  bot: boolean;
}

/** The clean-up of a list, as GET /lists/{id}/cleanup answers (`cleanup` is null for a list without one). */
export interface ListCleanup {
  condition: "in_list";
  days: number;
  action: "archive";
  /** Who saved it first. */
  created_by: AutomationPerson;
  /** Who saved it last, whose rights it runs with on a personal board. */
  updated_by: AutomationPerson;
  paused: boolean;
  /** Only given to editors. needs_review: paused when the board became a team's, saving starts it again. */
  paused_reason?: "inactive" | "not_editor" | "needs_review";
}

export type AutomationActionKind =
  | "move"
  | "copy"
  | "add_label"
  | "remove_label"
  | "add_member"
  | "set_due"
  | "clear_due"
  | "complete_due"
  | "archive"
  | "set_marker"
  | "clear_marker";

/** One step of a list's automation; a kind takes one of the fields. */
export interface AutomationAction {
  kind: AutomationActionKind;
  list_id?: string;
  label_id?: string;
  user_id?: string;
  days?: number;
  marker?: string;
  /** Where a move or copy puts the card in the target list; the server reads a missing one as the bottom. */
  placement?: "top" | "bottom";
}

/** A rule of a list's automation, as GET /lists/{id}/automations answers. */
export interface AutomationRule {
  id: string;
  created_by: AutomationPerson;
  updated_by: AutomationPerson;
  paused: boolean;
  /** Only given to editors. needs_review: paused when the board became a team's, saving starts it again. */
  paused_reason?: "inactive" | "not_editor" | "needs_review";
  actions: AutomationAction[];
}

/** What GET /lists/{id}/automations answers: the rules in the order they run, and what may be saved. */
export interface ListAutomations {
  rules: AutomationRule[];
  limits: { rules: number; actions_per_rule: number; copies: number };
}

/** Answer of GET /api/admin/link-previews/cache. */
export interface LinkPreviewCacheStats {
  entries: number;
  /** Stored pictures and icons. */
  image_files: number;
  size_bytes: number;
}

/** A linked page of a card; its pictures are at /api/cards/{id}/link-preview-image. */
export interface LinkPreview {
  url: string;
  title: string;
  description: string;
  site_name: string;
  has_image: boolean;
  has_favicon: boolean;
  /** The card's title is just this address. */
  is_title: boolean;
}

/** A card as the board view shows it. */
export interface CardSummary {
  id: string;
  /** The card's number on its board, and its reference with the board's slug, like LT-42. */
  number: number;
  ref: string;
  list_id: string;
  title: string;
  position: number;
  has_description: boolean;
  due_at: string | null;
  due_complete: boolean;
  start_at: string | null;
  cover_color: string | null;
  archived: boolean;
  /** New cards of the board can be made as copies of this card. */
  is_template: boolean;
  /** One emoji in front of the title, set by hand or by a list automation; missing on boards that an earlier build saved for offline reading. */
  marker?: string | null;
  label_ids: string[];
  member_ids: string[];
  checklist_total: number;
  checklist_done: number;
  comment_count: number;
  attachment_count: number;
  cover_attachment_id: string | null;
  /** A card that blocks this one is not done yet. */
  blocked: boolean;
  /** This card is not done and blocks a card that is not done either. */
  blocking: boolean;
  link_count: number;
  /** The first preview of the addresses in the title and description, once fetched. */
  link_preview: LinkPreview | null;
  /** The emoji on the card; the card detail names the people too. Missing on boards that an earlier build saved for offline reading. */
  reactions?: ReactionCount[];
  /** The user watches this card itself. */
  watching: boolean;
  updated_at: string;
}

export interface BoardView {
  board: Board;
  my_role: BoardRole;
  /** The viewer may read the board's recorded changes (the activity panel). */
  can_see_activity: boolean;
  /** The viewer may read the board's log: members the activity setting shows the changes to. */
  can_see_log: boolean;
  members: BoardMember[];
  teams: BoardTeam[];
  /** The user watches the board. */
  watching: boolean;
  /** The board's old slugs, which still lead to it; only its owner gets them. */
  slug_aliases: string[];
  labels: Label[];
  lists: List[];
  cards: CardSummary[];
}

export interface ChecklistItem {
  id: string;
  text: string;
  done: boolean;
  position: number;
}

export interface Checklist {
  id: string;
  title: string;
  position: number;
  items: ChecklistItem[];
}

/** How many people reacted to an item with one emoji; `mine` says whether the user is one of them. */
export interface ReactionCount {
  emoji: string;
  count: number;
  mine: boolean;
}

/** A reaction with the first few people behind it. */
export interface Reaction extends ReactionCount {
  users: { id: string; name: string }[];
}

export interface Comment {
  id: string;
  user_id: string;
  user_name: string;
  avatar_color: string;
  avatar_url: string | null;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
  body: string;
  created_at: string;
  edited_at: string | null;
  attachments: Attachment[];
  reactions: Reaction[];
  refs: CardTokenRefs;
}

/** A comment (`kind` "comment", with `body`) or a recorded change (`kind` is the activity kind, `data` its details). The actor fields are null once the account is gone. */
export interface ActivityItem {
  id: string;
  kind: string;
  user_id: string | null;
  user_name: string | null;
  avatar_color: string | null;
  avatar_url: string | null;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
  created_at: string;
  body: string | null;
  edited_at: string | null;
  data: Record<string, unknown> | null;
  /** The files of a comment; empty for changes. */
  attachments: Attachment[];
  /** Of a comment; recorded changes have none. */
  reactions?: Reaction[];
  /** Of the tokens in a comment. */
  refs?: CardTokenRefs;
}

/** A page of a card's activity, newest first; `has_more` says that older items exist, `changes_included` that recorded changes may be among them (not for comments only, and not for people who may not see them). */
export interface ActivityPage {
  items: ActivityItem[];
  has_more: boolean;
  changes_included: boolean;
}

/** A recorded change on a board; `card_id` and `card_title` are null for board-level changes and once the card is deleted. */
export interface BoardActivityItem {
  id: string;
  kind: string;
  user_id: string | null;
  user_name: string | null;
  avatar_color: string | null;
  avatar_url: string | null;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
  created_at: string;
  card_id: string | null;
  card_title: string | null;
  data: Record<string, unknown> | null;
}

export interface BoardActivityPage {
  items: BoardActivityItem[];
  has_more: boolean;
}

/** A row of the board log: an activity item and the names of the person and the team it is about, as they are now. */
export interface BoardLogItem extends BoardActivityItem {
  /** Null for an account that is gone, and for a row about no person. */
  subject_user_name: string | null;
  /** Null for a team the viewer is not in, a team that is gone, and a row about no team. */
  subject_team_name: string | null;
}

/** A change the user or one of their bots made, on one of the boards they can read (GET /api/me/activity). */
export interface MyActivityItem {
  id: string;
  kind: string;
  /** The actor; null once the account is gone. */
  user_id: string | null;
  user_name: string | null;
  created_at: string;
  board_id: string;
  board_title: string;
  card_id: string | null;
  card_title: string | null;
  data: Record<string, unknown> | null;
}

/** A bot the user manages (GET /api/me/bots); the team is null for a personal bot. */
export interface MyBot {
  id: string;
  name: string;
  avatar_color: string;
  avatar_url: string | null;
  team_id: string | null;
  team_name: string | null;
}

export interface MyActivityPage {
  items: MyActivityItem[];
  has_more: boolean;
}

export interface Attachment {
  id: string;
  card_id: string | null;
  /** Set for a file added through a comment box. */
  comment_id: string | null;
  filename: string;
  content_type: string;
  size_bytes: number;
  uploaded_by: string | null;
  created_at: string;
  /** The uploader deleted the file: only the name and type are left, shown as a placeholder. */
  is_deleted: boolean;
}

/** What a reader may know of a card that a #card:<id> token names: its reference and title. */
export interface CardTokenRef {
  number: number;
  ref: string;
  title: string;
  board_id: string;
}

/** The tokens of a text by card id; a card the reader may not read (or that is gone) is null. */
export type CardTokenRefs = Record<string, CardTokenRef | null>;

export interface CardDetail extends CardSummary {
  board_id: string;
  /** "inbox" for a card of the personal inbox, which has no labels, members, links or reactions. */
  board_kind: "board" | "inbox";
  description: string;
  /** Of the tokens in the description. */
  refs: CardTokenRefs;
  created_by: string;
  created_at: string;
  labels: Label[];
  members: Person[];
  checklists: Checklist[];
  comments: Comment[];
  reactions: Reaction[];
  attachments: Attachment[];
  link_previews: LinkPreview[];
  /** Addresses whose preview is still to be fetched. */
  pending_link_previews: string[];
  /** Addresses an editor removed the preview of. */
  dismissed_link_previews: string[];
}

export interface MoveResult {
  id: string;
  position: number;
  renumbered: boolean;
  /** The list the card is in after the move: not the one it was moved to when an automation of that list sent it on. */
  list_id?: string;
  /** The list the card was moved into has an automation that ran; the card may have changed, so the board is read again. */
  automation_ran?: boolean;
}

/** A card found by the global search, with where it lives. */
export interface SearchResult {
  id: string;
  number: number;
  ref: string;
  title: string;
  board_id: string;
  board_title: string;
  list_id: string;
  list_title: string;
  labels: Label[];
}

export type ArchiveKind = "cards" | "lists";

/** An archived card with where it came from and who archived it, as far as the activity log knows. */
export interface ArchivedCard extends CardSummary {
  list_title: string;
  archived_at: string;
  archived_by: { user_id: string; name: string; avatar_color: string; avatar_url: string | null; bot?: BotInfo | null } | null;
  /** The list whose clean-up archived the card, when nobody did (a team board's automation); null otherwise. */
  archived_by_cleanup_list_id: string | null;
}

/** card_count counts all cards of the list. */
export interface ArchivedList extends List {
  card_count: number;
}

/** One page of archived cards or lists; only the kind asked for is filled. `next` is the cursor of the following page. */
export interface ArchivedPage {
  cards: ArchivedCard[];
  lists: ArchivedList[];
  next: string | null;
}

export type RegistrationMode = "open" | "invite" | "admin";

/** Public: how people can sign up (GET /auth/registration). */
export interface RegistrationInfo {
  mode: RegistrationMode;
  is_first_account: boolean;
  /** The server can send email: "Forgot password?" works and invites can be mailed. */
  mail_enabled: boolean;
  /** The instance's colour theme for people who picked none; empty is the built-in one. */
  default_color_theme: string;
  /** The external providers the login page offers; empty while single sign-on is off. */
  login_providers: LoginProvider[];
}

export interface LoginProvider {
  id: string;
  /** Name on the button. */
  name: string;
}

/** An external account linked to the user (GET /me/identities). */
export interface Identity {
  provider: string;
  name: string;
  email: string;
  linked_at: string;
  /** False for an account linked at an issuer that is no longer in use; it cannot log in. */
  is_current: boolean;
  /** False for GitHub, which cannot prove a recent sign-in, so it cannot open sudo mode. */
  can_confirm_identity: boolean;
}

export interface Identities {
  identities: Identity[];
  /** False for an account that only signs in through a provider. */
  has_password: boolean;
}

/** Public: what an invite link leads to (GET /invites/{token}). */
export interface InviteInfo {
  valid: boolean;
  team_name: string | null;
}

export interface WindowCounts {
  last_24h: number;
  last_7d: number;
}

export interface DeliveryCounts {
  sent: WindowCounts;
  failed: WindowCounts;
  dropped: WindowCounts;
}

/** GET /admin/overview: a few numbers about the instance. */
export interface AdminOverview {
  active_users: number;
  deactivated_users: number;
  /** Active people who made a request in the window. */
  users_seen_7d: number;
  users_seen_30d: number;
  logins_succeeded: WindowCounts;
  logins_failed: WindowCounts;
  notifications_created: WindowCounts;
  push: DeliveryCounts;
  mail: DeliveryCounts;
  summary: DeliveryCounts;
  boards: number;
  cards: number;
  /** Attachments, background photos and the link preview cache. */
  file_bytes: number;
  database_bytes: number;
  uptime_seconds: number;
  version: string;
  commit: string;
}

export interface ServerSettings {
  registration_mode: RegistrationMode;
  /** Version and commit of the running server; "dev" or "unknown" for a build without them. */
  version: string;
  commit: string;
  /** Largest accepted upload in megabytes. */
  max_upload_mb: number;
  /** Uploads each user may keep, in MiB, unless their own limit says otherwise; 0 is unlimited. */
  storage_limit_mb: number;
  /** Whether cards show previews of the web pages they link to. */
  link_previews_enabled: boolean;
  /** Size the cache of preview pictures may reach, in megabytes. */
  link_preview_cache_mb: number;
  /** Largest picture or icon of a preview that is stored, in KiB. */
  link_preview_image_max_kb: number;
  /** Trello API key for the account import; empty while not set. */
  trello_api_key: string;
  /** The colour theme of everybody who picked none; empty is the built-in one. */
  default_color_theme: string;
  /** Days the audit log keeps its entries; 0 keeps them for ever. */
  audit_retention_days: number;
  /** Whether browsers may get push notifications; false while the public URL is not https. */
  push_enabled: boolean;
  /** Host suffixes of push services besides Google, Mozilla, Apple and Microsoft, comma separated. */
  push_extra_hosts: string;
  /** Whether people may get mail copies of their notifications (the digests); they need mail set up too. */
  notification_mail_enabled: boolean;
  /** Whether people may get the summary email; they need mail set up too. */
  daily_summary_enabled: boolean;
  /** Names the key of the push subscriptions; empty until the first browser asked for it. */
  vapid_key_id: string;
  /** The most actions a list automation may have when it is saved. */
  automation_actions_per_rule: number;
  /** The most rules a list's automation may have when a rule is added. */
  automation_rules_per_list: number;
  smtp_host: string;
  smtp_port: number;
  smtp_tls: string;
  smtp_username: string;
  /** The password itself is never sent; this says whether one is stored. */
  smtp_password_set: boolean;
  smtp_from_address: string;
  smtp_from_name: string;
  /** The Reply-To of every mail; empty sets none. */
  smtp_reply_to: string;
  /** Base of the links in emails. */
  public_url: string;
  mail_enabled: boolean;
  oidc_issuer: string;
  oidc_client_id: string;
  /** The secret itself is never sent; this says whether one is stored or set by the environment. */
  oidc_client_secret_set: boolean;
  oidc_name: string;
  oidc_scopes: string;
  /** Signing out of Lanes signs out at the provider too. */
  oidc_rp_logout: boolean;
  /** The claim of the ID token that holds the person's groups; empty while teams from groups are off. */
  oidc_groups_claim: string;
  /** A group can make people instance admins, in sessions made with the OIDC provider. */
  oidc_groups_grant_admin: boolean;
  /** Fields (issuer, client_id, client_secret, name, scopes, rp_logout) the environment fixes. */
  oidc_env_fields: string[];
  /** The address to register at the provider; empty while Lanes has no public address. */
  oidc_redirect_url: string;
  /** The address to register at the provider as the one it may send people to after signing them out; empty while Lanes has no public address. */
  oidc_post_logout_url: string;
  oidc_enabled: boolean;
  google_client_id: string;
  google_client_secret_set: boolean;
  /** The fields of the Google client the environment fixes (client_id, client_secret). */
  google_env_fields: string[];
  google_enabled: boolean;
  github_client_id: string;
  github_client_secret_set: boolean;
  github_env_fields: string[];
  github_enabled: boolean;
}

export interface AdminUser extends User {
  deactivated: boolean;
  last_login_at: string | null;
  last_active_at: string | null;
  /** The person or team that owns a bot; empty for people. */
  bot_owner: string;
  storage_used_bytes: number;
  /** The user's own quota in MiB: null follows the server setting, 0 is unlimited. */
  storage_limit_mb: number | null;
  /** The admin right was given by a group of the OIDC provider. */
  admin_via_sso: boolean;
  /** The account has two-step verification on, which an admin may turn off for someone who lost their device. */
  two_factor_enabled: boolean;
}

export type InviteStatus = "active" | "expired" | "used" | "revoked";

export interface Invite {
  id: string;
  /** Only in the response that creates the invite. */
  token?: string;
  team_id: string | null;
  team_name: string | null;
  created_by_name: string | null;
  created_at: string;
  expires_at: string;
  max_uses: number;
  uses: number;
  status: InviteStatus;
}

/** A Trello member to be mapped to a Lanes user; suggestions come without an email. */
export interface TrelloMember {
  id: string;
  full_name: string;
  username: string;
  suggestions: Pick<User, "id" | "name" | "avatar_color">[];
}

/** Answer of GET /api/import/trello/account. The token itself never reaches the browser. */
export interface TrelloAccount {
  /** The instance's Trello API key; empty when people have to bring their own. */
  api_key: string;
  connected: boolean;
  trello_username?: string;
  expires_at?: string;
}

/** A board of the connected Trello account (GET /api/import/trello/boards). */
export interface TrelloBoard {
  id: string;
  name: string;
  workspace_id: string | null;
  workspace_name: string | null;
  last_activity: string | null;
  closed: boolean;
  /** A Lanes board of the user that came from this Trello board. */
  imported_board_id: string | null;
}

export type TrelloImportBoardState = "pending" | "running" | "done" | "failed";

export interface TrelloImportBoard {
  trello_id: string;
  team_id: string | null;
  name: string;
  state: TrelloImportBoardState;
  board_id: string | null;
  cards: number;
  files: number;
  warnings: string[];
  error?: string;
}

/** Progress of an account import (GET /api/import/trello/imports/{id}). */
export interface TrelloImport {
  id: string;
  status: "queued" | "running" | "done" | "done_with_errors" | "failed" | "cancelled";
  /** 1 for the import that starts next; only while queued. */
  queue_position?: number;
  error?: string;
  started_at: string;
  finished_at: string | null;
  cards_done: number;
  files_done: number;
  boards_total: number;
  boards_done: number;
  boards: TrelloImportBoard[];
}

/** A photo of the library of a board's owner, which every board of that owner can use as its background. */
export interface BackgroundPhoto {
  id: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  uploaded_by: string | null;
  created_at: string;
  /** How many boards have it as their background. */
  in_use_by: number;
  /** The caller manages the library and no board uses the photo. */
  can_delete: boolean;
}

/** Answer of POST /api/import/trello: the new board and what could not be carried over. */
export interface TrelloImportResult {
  board: Board;
  warnings: string[];
}

/** Answer of POST /api/import/trello/preview. */
export interface TrelloPreview {
  board_name: string;
  is_public: boolean;
  summary: {
    lists: number;
    cards: number;
    archived_cards: number;
    labels: number;
    checklists: number;
    checklist_items: number;
    comments: number;
  };
  members: TrelloMember[];
  warnings: string[];
}

/** A kind of card link; board_id is null for a global type. */
export interface LinkType {
  id: string;
  board_id: string | null;
  outward_name: string;
  inward_name: string;
  symmetric: boolean;
  /** The card at the outward end has to be done before the inward card can go on. */
  blocks_target: boolean;
  /** How many links use the type. */
  link_count: number;
}

/** The card at the other end of a link; a reader without access only gets `hidden`. */
export interface LinkedCard {
  hidden: boolean;
  id?: string;
  /** The reference like LT-42; left out for a hidden card. */
  ref?: string;
  title?: string;
  board_id?: string;
  board_title?: string;
  list_id?: string;
  list_title?: string;
  /** Left out for a hidden card, whose progress the reader must not learn. */
  done?: boolean;
  /** The card's emoji marker; left out for a hidden card and for a card without one. */
  marker?: string;
}

/** A link as seen from one card: `name` is the type's name for this card's end. */
export interface CardLink {
  id: string;
  link_type_id: string;
  name: string;
  direction: "outward" | "inward";
  blocks_target: boolean;
  other: LinkedCard;
}

/** A group of the OIDC provider mapped to a role in a team, or to instance admin with neither team nor role. */
export interface GroupMapping {
  group: string;
  team_id: string;
  role: TeamRole | "";
}

/** The groups of the admin's own SSO session, to suggest group names. */
export interface MyGroups {
  groups: string[];
}

export interface GroupMappings {
  mappings: GroupMapping[];
  /** How many memberships a sign-in gave; emptying the claim turns them into ordinary ones. */
  granted_members: number;
  /** How many instance admins a sign-in made; emptying the claim or turning the admin switch off takes the right from them. */
  granted_admins: number;
}

export interface NamedRef {
  id: string;
  name: string;
}

/** A board in the admin panel: metadata only, no content. */
export interface AdminBoard {
  id: string;
  title: string;
  /** Exactly one of the two owners is set. */
  owner_user: NamedRef | null;
  owner_team: NamedRef | null;
  /** Null once the account that made the board is gone. */
  created_by: NamedRef | null;
  visibility: Visibility;
  archived: boolean;
  member_count: number;
  card_count: number;
  last_activity: string;
  created_at: string;
  /** The calling admin can already open the board. */
  is_member: boolean;
}

/** One row of the server's audit log. */
export interface AuditEntry {
  id: number;
  at: string;
  /** Null for a visitor who was not logged in, and for an account that is gone. */
  actor: { id: string; name: string; email: string } | null;
  actor_kind: "person" | "bot" | "token" | "anonymous";
  address: string;
  kind: string;
  target_type: string;
  target_id: string;
  details: Record<string, unknown>;
}

export interface AuditPage {
  entries: AuditEntry[];
  next_cursor: string | null;
}

export interface AdminBoardPage {
  boards: AdminBoard[];
  next_cursor: string | null;
}

/** A file of the Storage page: one of the user's own uploads that counts against their quota. */
export interface MyFile {
  source: "attachment" | "chat_file" | "background_photo";
  id: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  created_at: string;
  kind: "card" | "comment" | "chat" | "board_photo" | "draft";
  /** False when the user cannot read the place of the file any more; its ids and titles are then null. */
  is_readable: boolean;
  board_id: string | null;
  board_title: string | null;
  card_id: string | null;
  card_title: string | null;
  channel_id: string | null;
  channel_name: string | null;
  team_id: string | null;
  team_name: string | null;
  can_delete: boolean;
  /** The file is on a card of the personal inbox: no ids or titles, but the page names it. */
  in_inbox: boolean;
}

export interface MyFilesPage {
  items: MyFile[];
  next_cursor: string | null;
  storage_used_bytes: number;
  storage_limit_mb: number;
}

/** What a cleanup of old files finds, or has deleted. */
export interface CleanupSummary {
  count: number;
  bytes: number;
}

/** One batch of the cleanup: what it deleted, and how many files are still to go. */
export interface CleanupResult extends CleanupSummary {
  remaining: number;
}

/** A card of the inbox listing: the summary and the beginning of its description. */
export interface InboxCard extends CardSummary {
  description_excerpt: string;
}

/** What `GET /api/inbox` answers; the ids are null until the first card was added. */
export interface InboxView {
  board_id: string | null;
  list_id: string | null;
  cards: InboxCard[];
  archived_count: number;
}
