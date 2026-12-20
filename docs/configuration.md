# Configuration

Flags or environment variables of `lanes` (they apply to `serve` and `migrate`; `lanes mcp` takes only the two MCP variables below):

| Variable | Default | Meaning |
|----------|---------|---------|
| `DATABASE_URL` | required by `serve` and `migrate` | PostgreSQL connection URL. The pool holds at most 10 connections, or one per CPU on machines with more; `pool_max_conns=N` in the URL (or key=value string) sets another maximum. Postgres allows 100 connections by default, shared by all clients |
| `LISTEN_ADDR` | `:8000` | Address the HTTP server listens on |
| `COOKIE_SECURE` | `false` | Always mark the session cookie Secure. Not needed when `PUBLIC_URL` is an `https://` address, which does it too; see [Public URL and HTTPS](#public-url-and-https) |
| `ATTACHMENTS_DIR` | `/var/lib/lanes/files` | Directory where uploaded files are stored |
| `MIN_FREE_DISK_MB` | `512` | Free space that uploads must leave on the filesystem of `ATTACHMENTS_DIR`. A file that would leave less is refused with `507 Insufficient Storage` ("the server is low on disk space ..."); `0` turns the check off. Applies to every write to the file store; uploads, photos and avatars get the 507, link previews are skipped and a Trello import records the error |
| `MAX_UPLOAD_MB` | `25` | Initial largest accepted upload in megabytes. Instance admins change it (1 to 1024) in the server settings, and the stored value wins |
| `REGISTRATION_MODE` | `open` | Initial registration mode: `open`, `invite` or `admin`. Instance admins change it later in the server settings, and the stored value wins. The first account can always register |
| `REGISTRATION_OPEN` | `true` | Deprecated: `false` means `REGISTRATION_MODE=admin`; `REGISTRATION_MODE` wins when both are set |
| `SMTP_HOST` | empty | SMTP server for outgoing mail; mail is off while this, `SMTP_FROM_ADDRESS` or `PUBLIC_URL` is empty |
| `SMTP_PORT` | `587` | SMTP server port |
| `SMTP_TLS` | `starttls` | Connection security: `none`, `starttls` or `tls` (TLS from the start, usually port 465) |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | empty | SMTP login; no username means no authentication |
| `SMTP_FROM_ADDRESS`, `SMTP_FROM_NAME` | empty, `Lanes` | Sender of outgoing mail |
| `SMTP_REPLY_TO` | empty | Reply-To address of outgoing mail; none is set while empty. An initial value, the stored setting wins |
| `NOTIFICATION_MAIL_ENABLED` | empty (on) | Mail copies of notifications (the digests) on (`true` or empty) or off (`false`) until an instance admin stores a choice in the server settings. They are sent only while mail is set up. See [Mail copies of notifications](#mail-copies-of-notifications) |
| `DAILY_SUMMARY_ENABLED` | empty (on) | The summary email on (`true` or empty) or off (`false`) until an instance admin stores a choice in the server settings. It is sent only while mail is set up. See [Summary email](#summary-email) |
| `TRELLO_API_KEY` | empty | Initial Trello API key (of a Trello Power-Up) for importing whole Trello accounts. Instance admins change it under "Integrations" on the General tab of the server settings, and the stored value wins. Without a key, people paste their own key and token |
| `TLS_SELF_SIGNED` (`--tls-self-signed`) | `false` | Lanes serves HTTPS itself with a self-signed certificate; see [Serving HTTPS yourself](#serving-https-yourself) |
| `TLS_CERT`, `TLS_KEY` | empty | Serve HTTPS with this certificate chain and private key (PEM files) instead |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | empty | Login with an OIDC provider (Keycloak, Authentik, Zitadel, ...); see [Single sign-on](#single-sign-on-oidc). The login button shows while the issuer, client id and `PUBLIC_URL` are set |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | empty | "Sign in with Google" (fixed issuer `https://accounts.google.com`); see [Google](#google). Both and `PUBLIC_URL` are needed |
| `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET` | empty | "Sign in with GitHub" (an OAuth app); see [GitHub](#github). Both and `PUBLIC_URL` are needed |
| `OIDC_NAME`, `OIDC_SCOPES` | `SSO`, `openid email profile` | Name on the button ("Sign in with ...") and the scopes asked for |
| `OIDC_RP_LOGOUT` | empty (off) | `true` or `false` fixes whether logging out of Lanes signs out at the OIDC provider too; empty leaves it to the switch in Server settings, which is off until turned on. See [Sign-out at the provider](#sign-out-at-the-provider) |
| `PUBLIC_URL` | empty | Address people reach Lanes at (`https://lanes.example.com`), the start of every link in a mail. An `https://` address also makes the session cookie `Secure`; see [Public URL and HTTPS](#public-url-and-https) |
| `PUSH_ENABLED` | empty (on when `PUBLIC_URL` is `https://`) | Web Push notifications on (`true`) or off (`false`) until an instance admin stores a choice on the General tab; push is always off without an `https://` public URL. See [Push notifications](#push-notifications) |
| `PUSH_EXTRA_HOSTS` | empty | Host suffixes of push services besides the known ones (Google, Mozilla, Apple, Microsoft), comma separated, for a self-hosted push server; an initial value, the stored setting wins. See [Push notifications](#push-notifications) |
| `METRICS_TOKEN` | empty | Bearer token that opens `GET /metrics` for Prometheus; without it the endpoint answers 404. See [Metrics](#metrics) |
| `TRUSTED_PROXIES` | empty (the pod sets loopback) | Comma separated IP addresses and CIDR ranges of the reverse proxies in front of Lanes; their `X-Forwarded-For` is believed, so rate limits and logs see the real client; see [Client address](#client-address) |
| `LANES_URL`, `LANES_TOKEN` | required by `lanes mcp` | Address of the Lanes instance and the API token the stdio MCP server uses (`--url`, `--token`); see [mcp.md](mcp.md) |

**Storage quota.** Instance admins can limit what each user keeps uploaded (server setting
`storage_limit_mb`, in MiB, on the General tab; 0, the default, is unlimited) and give single users
their own limit in the Users tab (0 for unlimited, empty to follow the server setting). It counts
the attachments, chat files and board background photos the user uploaded; avatars and link preview pictures
do not count. An upload over the limit is refused with `403`, existing files stay. A bot has its
own usage and limit (the server setting unless an admin gave it one). People see their usage, and can delete files or clean up old ones, on
Settings > Storage. The free disk space check (`MIN_FREE_DISK_MB`) applies in addition.

**Audit log.** Instance admins see who did what in the "Audit log" tab of the server settings:
logins and failed logins, password and token events, invites, admin actions and every setting
change with its old and new value (secrets only as "changed"). Rows are kept for
`audit_retention_days` (default 365, 0 keeps everything; General tab, changing it needs a recent
password confirmation) and deleted by an hourly job. A failed login keeps nothing of
the typed text and every row the client address; see "Instance audit log" in [design.md](design.md).

**Link previews.** A card whose title or description holds web addresses shows a preview (picture,
title, description, site). The server fetches the pages itself (only public addresses on ports 80
and 443, at most 60 pages per minute) and stores the pictures, so browsers never contact the
linked sites. Instance admins can turn the feature off on the General tab of the server settings
(`link_previews_enabled`, on by default). Previews are cached per board for 7 days (failures for
1 day). The pictures use the attachment directory; the cache may grow to `link_preview_cache_mb`
(1024 MB by default, also on the General tab), after which the least recently used pictures are
deleted. A picture or icon over `link_preview_image_max_kb` (5120 KiB by default, 16 to 5120, same
tab) is not stored; the preview then shows without it. The pictures belong to nobody's storage
quota. One board gets at most 100 new fetches per hour.

**List automation limits.** A list may have at most `automation_rules_per_list` rules (default 1,
1 to 10), run top to bottom when a card is added to the list, and each rule at most
`automation_actions_per_rule` actions (default 10, 1 to 50). Both are on the General tab of the server
settings and need no password confirmation. A rule has at most one move, and the rules of a list have at
most 3 copies together; those two are fixed. The limits are checked when a rule is saved, never when it
runs: lowering one stops nothing that exists, but a new rule in a list that has enough rules is refused
and so is saving a rule that is longer than the new limit again, until it is trimmed (removing a rule
always works). A high value costs time: every card that arrives in the list runs all its rules inside
one transaction that holds the board locked, so at the maxima (10 rules of 50 actions) a single arrival
can take 500 to 1,500 statements, during which nobody else changes that board.

**List clean-up.** A list may have a clean-up: cards that have been in it for more than N days (1 to 365,
counted from when the card entered the list) are archived. If cards disappear from a board, look at the
list's "Automation" dialog. A background job checks the clean-ups every hour (and once at start), with
the rights of the person who saved the clean-up: it does nothing if that person is deactivated or no
longer an editor of the board, and nothing on boards that are archived or templates. On a board that a
team owns the clean-up (and every list rule) belongs to the team instead: it runs as the team and keeps
running when the person who saved it leaves, loses their role or is deactivated, and every editor of the
board may change or remove it; the audit log (`board.automation_saved`, `board.automation_removed`) and the
board's activity record each change. A clean-up or rule that was paused when its board became the team's
stays paused until an editor saves it again. It archives at most
50 cards per board and round and goes on with the next round until nothing is left or 30 seconds are
over, so a list with a thousand old cards is emptied within one run. The archived cards can be restored
(and then stay for N more days), nobody is notified, and each card keeps its "archived" entry in the
activity. The interval, the cap and the 30 seconds are fixed, not settings, and there is no
environment variable.

The SMTP variables and `PUBLIC_URL` are initial values: instance admins change them on the
"Email" tab of the server settings (with a "Send test mail" button), and the stored values win.
The SMTP password is write-only there (never shown again) and stored in plain text in the
database. Every user may make the server send 50 emails per hour (test mails, invite mails and admin
reset links), "Forgot password?" sends at most 3 mails per address and takes 20 requests per
client address and hour; the counts are kept in memory (a restart resets them). At most 4
password hashes run at once; more requests wait 2 seconds and then get a `503`. Login allows 10
failed attempts per account and 30 per client address (per /64 for IPv6) in 15 minutes; a
password reset lets a locked-out owner back in at once. Sign-up allows 10 attempts per client
address and hour. These limits are fixed, not settings; see "Abuse limits" in [design.md](design.md). The client address is explained
below.

Two-step verification is optional per user (Settings, Security; the admin reset and the account's
own controls are in "Two-step verification" in [design.md](design.md)). For an account that has it,
the password login gives the browser a 5 minute challenge after the right password, and the session
starts with a code from the authenticator app or a recovery code. Signing in with Google, GitHub or
the OIDC provider never asks for one. Turning it on needs a confirmed email address while mail is
set up (the page offers "Send confirmation mail"); without mail it is allowed and an admin is the
way out. The authenticator secrets are sealed with
the key `two_factor_key`, which is generated on first use and kept in the `server_settings` table,
like the Trello key but separate from it. A database backup keeps it; losing it makes every second
factor unreadable and an admin has to reset them. The second step allows 5 wrong codes per
challenge, 10 per account and 30 per client address in 15 minutes and 50 per account and day, and
starting it 10 times per account and 30 per address in 15 minutes; the counts are kept in memory
like the login limits. Turning it off, making new recovery codes and linking a login provider ask for
a current code and count on the same limits. With mail set up, the owner gets a mail when two-step
is turned on or off, new recovery codes are made, a recovery code is used and when the password was
used but the second step failed (at most 3 such mails per user and hour).

## Push notifications

With push on, a browser that was allowed to ("Turn on push notifications in this browser" in the
profile, Notifications) gets the notifications the user chose for the desktop notifications also
when Lanes is closed. They are encrypted for the browser (RFC 8291) and sent through the push
service of the browser maker; that service sees which browser gets a message and when, never the
text. Users can hide the text of push notifications in their profile, which also keeps card and
board names off a lock screen.

- **Needs HTTPS.** Browsers allow a service worker over `https://` (and on `localhost`) only, so push
  is off, and cannot be turned on, while `PUBLIC_URL` is not `https://`. See
  [Public URL and HTTPS](#public-url-and-https). On iPhone and iPad it works for a web app added to
  the Home Screen only.
- **Egress.** The server sends over HTTPS (port 443) to the push services of the browsers: outbound
  access to `fcm.googleapis.com` (Chrome, Edge, Android), `updates.push.services.mozilla.com`
  (Firefox), `web.push.apple.com` (Safari) and `*.notify.windows.com` (Edge on Windows). Only
  these hosts are accepted as subscription addresses. The server connects to public addresses
  only and follows no redirect.
- **More push services.** For a self-hosted push server, add its host name (a suffix: it covers
  subdomains) in "More push services" on the General tab, or with `PUSH_EXTRA_HOSTS` for the first
  start. Changing it needs your password. A listed host gets a signed token that it can reuse
  for up to 12 hours, and it learns the address of every browser that uses it, so list only hosts
  you trust. Each entry needs two labels and no wildcard, port or address.
- **Limits.** Ten devices per account; a device that the push service reports as gone is deleted
  at once, and one that fails ten times in a row too. Removing a device from another device is
  remembered for 90 days (a hash of its address) so that the removed browser does not bring it
  back by itself.
- **The keys.** The server makes a key pair (VAPID, RFC 8292) the first time a browser asks for it
  and keeps it in the database next to the other secrets; it is in your backups and no route
  returns it. A browser's subscription belongs to that key. "Reset push keys" on the General tab (needs
  your password) makes a new pair and deletes every subscription, so all devices have to turn push
  on again; do it only if the database may have leaked.
- **Turning it on.** Each person turns push on for a browser in their profile, Notifications ("Turn on
  push notifications in this browser"; it asks the browser for permission and needs the desktop
  notifications switched on, whose kind switches push follows). The block lists their devices, can
  remove them and hides the text of push notifications. Once a browser has push, its open tab no longer
  shows desktop notifications: the service worker does, and not while a Lanes window is in front when
  "only when the Lanes tab is hidden" is on (Safari and every iPhone browser always show them).
- **Ending access ends push.** Signing out everywhere, a password change or reset and the
  deactivation of an account delete the account's subscriptions.

## Mail copies of notifications

People who turn them on in their profile (Notifications) get their unread notifications by mail, in
one digest, after a delay of 5, 10, 30 or 60 minutes (the default is 10). It needs mail to be set up
(the `SMTP_*` settings above) and the digests switched on
("Mail copies" under "Notifications outside the app" on the General tab, initially `NOTIFICATION_MAIL_ENABLED`); an operator with a small SMTP quota can turn the digests off there.

- **Only to a confirmed address.** Registration does not verify the address, so turning copies on
  first mails a link to the address of the account (at most 3 a day per person, besides the 50
  mails an hour); only after the link was used do copies go there. The page the link opens needs
  the person to be logged in. A changed address is not confirmed, which ends the copies.
- **What is mailed.** Notifications that are unread when the digest leaves, newer than the
  moment the copies were turned on and at most 7 days old, of the kinds the person chose
  (mentions, added to something, due soon, card updates). Chat messages are never mailed, mentions
  in chat are. Access is checked again for every entry; what a person lost access to is dropped.
  At most 24 digests per person and day. Deactivated accounts and bots get nothing.
- **Sender.** The sender address and name of the SMTP settings. There is no `Reply-To` unless you
  set "Reply-To address" (`SMTP_REPLY_TO`) on the Email tab. Every digest has `List-Unsubscribe`
  headers (one click, RFC 8058) and a link in its footer; both only turn that person's copies off.
- **Refused addresses.** When the mail server answers with a permanent error for the address (a 5xx
  reply to `RCPT TO`) in 3 digests in a row, the first at least 24 hours before the third (a full
  mailbox answers like that too), the copies of that person are turned off and their profile says why. Timeouts and temporary errors are retried and count for nothing. Bounces that
  arrive later at the sender address are not read. The summary email (below) uses the same address and
  the same count: refusals of either count together, and the third switches off both the copies and the summary.
- **The link key.** The links in the mails are signed with a key that the server makes the first
  time and keeps in the database (`mail_link_key`); it is in your backups and no route returns it.

## Summary email

A second mail, apart from the copies: once a day, on weekdays or once a week, at an hour the person
picks and in their time zone, one mail lists what needs their attention: overdue cards, cards due
today (this week for the weekly one), cards due in the next 1 to 14 days, cards assigned to them that
changed since the last summary, and the unread notifications. They choose all their boards or only some
(up to 100), cards assigned to them or all cards of those boards, and which of the five sections they
want. It needs mail set up and the summary switched on ("Summary email" under "Notifications outside
the app" on the General tab, initially `DAILY_SUMMARY_ENABLED`); its own switch, so that an operator can
stop the summaries without stopping the mentions.

- **Only to a confirmed address.** One confirmed address serves the copies and the summary: turning the
  summary on first mails a link (the same 3 a day and 50 an hour), and what the person chose is kept
  while they wait. A changed address is not confirmed, which ends the summary.
- **One per local day.** The server sends at most one summary per local date of the person, in the
  hour they chose or up to 6 hours after it if the server was down, but never past local midnight: for
  hours 22 and 23 the catch-up is 2 and 1 hours, and a summary missed past it is not replayed. A weekly
  summary is sent on the chosen weekday only (Sunday by default), so a missed one comes a week later. A
  skipped hour of a DST change is sent at the next hour, a repeated one once. At least 12 hours lie
  between two summaries, which stops a second one when someone moves their time zone east; the price is
  that moving the hour from 23:00 to 00:00 right after a summary skips that day. Changing the weekday of
  a weekly summary in the middle of a week can give two in that week, as the guard is one per day.
- **Nothing to say, nothing sent.** An empty summary is not mailed and not logged, and the day is used.
- **What it holds.** Titles of cards, the names of their boards and lists, due dates, and one line per
  unread notification in a stripped wording (who did what to which card): never descriptions, comments,
  checklist text, label or member names, attachment names or chat text. Only cards of boards the person is
  a member of (reading an instance or public board is no membership), none that are done or archived. The
  mail is built right before it is sent, so access lost since is respected. The subject has counts and
  never a title.
- **Unsubscribing.** The link in the mail and the `List-Unsubscribe` header only turn the summary off;
  the copies have their own link, and neither switches off the other.
- **Failures.** A temporary error is retried every 5 minutes while the hour's window is open; a permanent
  refusal of the address waits an hour and counts as above. A crash between the server marking the
  summary as sent and the mail server accepting it loses that summary and never doubles it; a timeout after
  the mail was handed over can, rarely, double one.
- **Time zones.** Each person's zone is stored with the summary (the page offers the browser's). The zone
  must be a real region name the database knows; a stored name a later Postgres upgrade drops pauses that
  person's summaries and the page asks them to pick another.

## Single sign-on (OIDC)

Register Lanes at your provider as a confidential client with the
authorization code flow, using the redirect address `PUBLIC_URL/api/auth/oidc/callback` (the
server settings page shows it), then set the issuer (the address whose
`/.well-known/openid-configuration` the provider serves), client id and client secret in the
environment or in Server settings, tab Single sign-on. A value from the environment wins over
one stored in the settings, field by field, and the page shows it as fixed. The secret is never
shown again once stored. It needs `PUBLIC_URL`: without it the button stays away.
Local email and password accounts keep working.

- A person's account is found by the issuer and the provider's user id (`sub`). The first
  time, an account without a password (one made by a provider login) with the same verified
  email (`email_verified`) is linked; an account with a password is never linked silently,
  because local sign-up does not verify email addresses and the account could belong to someone
  who registered the address first. Its owner signs in with the password and clicks "Link" in
  the profile instead. Otherwise a new account is created, under the registration mode (`open`;
  `invite` needs an invite link, so people open it and use the button on the register page;
  `admin` refuses). Only configure a provider you trust to verify addresses. The first account of
  an instance is always made with a password.
- Accounts made this way have no password; they can choose one in the profile (after confirming
  by signing in at the provider again), and can unlink the provider only once they have.

The Single sign-on tab has the same short "How to set up" guide for each provider, with the
exact redirect address and a copy button. For the generic provider:

1. In your provider (Keycloak, Authentik, Zitadel, ...) create a confidential client for the
   authorization code flow.
2. Allow the redirect URI `PUBLIC_URL/api/auth/oidc/callback`.
3. Enter the issuer address, client id and client secret; the scopes must include `openid`
   (`email` and `profile` give the email and the name).

### Sign-out at the provider

By default logging out of Lanes ends only the Lanes session; the person stays signed in at the
provider. The switch "Sign out at the provider as well" (Server settings, tab Single sign-on, or
`OIDC_RP_LOGOUT=true`) makes a logout after a login with the generic OIDC provider go on to the
provider's sign-out page (OpenID RP-Initiated Logout) and come back to the login page.

1. In your provider allow the post-logout redirect URI `PUBLIC_URL/login` for the client (the
   settings page shows it with a copy button). In Keycloak it is the client's "Valid post logout
   redirect URIs"; Authentik and Zitadel have a field of the same meaning. Without it the
   provider shows its own page or an error, and the Lanes session has ended in any case.
2. Switch it on. It applies to logins made after it was turned on; older sessions, sessions made
   with a password, Google or GitHub, and sessions of another issuer than the configured one log
   out of Lanes only.

What to know:

- Lanes keeps the ID token of such a login, in plain text like the client secret, until the
  session ends, to send it back as `id_token_hint` (a token over 8 KiB is not kept, and the
  sign-out then goes without it). Switching the setting off, in the settings or with `OIDC_RP_LOGOUT=false` at the next start,
  deletes the stored tokens, and a token stored before a switch is never used afterwards, even
  before it is erased (a job erases leftovers every 10 minutes). The same holds after every
  restart of the server, which cannot prove that the setting was never off in between: a session
  from before a restart signs out at the provider without the ID token hint, and the provider
  may ask the person to confirm. With several Lanes servers on
  one database give them the same `OIDC_RP_LOGOUT`. The token
  is never logged and no API returns it, with one exception: the sign-out address of the logout
  answer carries it as `id_token_hint`, once, to the browser of the session that logs out. The
  request log records only route, status and duration, never addresses or bodies.
- The address the browser is sent to comes from the provider's discovery document
  (`end_session_endpoint`) as Lanes last read it. A logout never waits for the provider: right
  after a restart, before anybody has started a login, or when the provider has no such endpoint,
  the logout stays at Lanes. The return address is always `PUBLIC_URL/login`.
- `POST /api/auth/logout` answers `200 {"end_session_url": "..."}` instead of `204` in this case;
  the web page follows it, other clients can ignore it.

### Teams from groups

Lanes can give people team roles from the groups their provider puts into the ID token, so that
a team does not have to be filled by hand. It is off until the admin names the claim, in Server
settings, tab Single sign-on, section "Teams from groups". It applies to the generic OIDC
provider only (Google has no groups, GitHub no ID token), and it has no environment variable:
a value the environment fixes could not be switched off in the page, and switching it off takes
rights away.

1. Make the provider send the groups in the ID token: Keycloak, a "Group Membership" mapper
   with "Add to ID token" (on a client scope, which you then add to the scopes of the OIDC
   settings); Authentik, a scope mapping that returns the groups; Okta, a groups claim; Zitadel,
   a claim from a role or an action. Lanes reads a top-level claim of the ID token (the
   userinfo endpoint is not asked): an array of strings, or one string. Names are never split on
   commas.
2. Enter the name of the claim (often `groups`) and add a mapping for each group: the exact
   group name (the field suggests the groups of your own SSO session, once you signed in with the
   provider after the claim was set; Lanes keeps up to 200 of them with the session and shows
   them to nobody else), a team and a role (`member`, `admin` or `owner`). Names are matched exactly, case
   and spaces included, with no pattern. Where your provider offers group ids or full paths
   (Entra ID object ids, Keycloak's full path), use them: a name can be created again by someone
   else after a group was renamed or deleted. Several groups for one team give the highest role.
   Saving the table asks for the password.

What to know:

- **Who controls the claim controls the access.** Map only groups that your identity
  administrators alone can change, and never a claim that is built from something people edit
  themselves.
- Groups are read at sign-in only, with no polling. A person who leaves a group keeps the team
  until their next SSO sign-in, and the team role works in password sessions and with API tokens
  meanwhile; sessions last 30 days. Ending the person's sessions at the provider or signing them
  out everywhere in Lanes shortens it.
- A sign-in adds the teams that the person's groups give, changes the role of a team that an
  earlier sign-in gave, and removes a team that an earlier sign-in gave and the groups no longer
  give. It never changes a membership that someone added by hand (also not to a higher role),
  an invite link's team included. Changing the role of a group-given member by hand makes the
  membership an ordinary one. Removing a group-given member by hand, or leaving the team,
  keeps the person out for as long as the group still gives that team; once it does not, a
  later sign-in after rejoining the group gives the team again.
- A person that a group put into a team gets a notice "You were added to the team X through
  your sign-in groups", and the team's member list marks the membership "via SSO".
- A sign-in never removes or demotes the last owner of a team. The row stays and the audit log
  says so once (`oidc.groups_synced`, `kept`) until the team has another owner.
- A person whose claim is missing counts as being in no group, so their group-given teams go at
  the next sign-in. A claim that cannot be read (a type that is not text or a list, more than
  1000 entries, or the markers `_claim_names` or `hasgroups` that Entra ID sends in place of a
  long list) skips the sync for that sign-in and writes `oidc.groups_unreadable`.
- Emptying the claim stops the sync. The memberships that groups gave become ordinary
  memberships, nobody is removed. Every change is in the audit log: `oidc.groups_synced` (teams
  and roles, never group names) and `oidc.group_mappings_changed`.

#### Instance admin from groups

A group can also make people instance admins. This is off until an admin turns on "Let groups
make people instance admins" in the same section (it has no environment variable either) and
chooses "Instance admin" as the target of a mapping, which has neither a team nor a role. Turning
the switch on and saving mappings to it ask for the password. It is the dangerous half of the
feature, so these rules apply on top of the ones above:

- **Whoever controls the provider, or can put themselves into a mapped group, gets full control
  of the instance.** Keep admin local where you can, and map teams only.
- The right works **only in the session whose sign-in with the provider gave or kept it**, and
  only while the switch is on and the provider works. In a password session of the same person, in
  an older session, in a session made without the group, and with an API token (which never
  carries admin rights) they are an ordinary user, and the web page shows them no admin settings.
- It is taken back at the person's next SSO sign-in after they left the group, and at once for a
  sign-in whose claim cannot be read (the teams are kept then, the admin right is not). Nothing
  else ends it sooner than these changes, which end every admin session when you save, so that
  the people who keep the right sign in again: turning the switch off, emptying the claim,
  changing which groups are mapped to Instance admin (removing one, or removing and adding it
  again), changing the issuer, clearing the client id or the public address (anything that stops
  the provider working; changing it back does not bring old sessions back). Of these, turning the
  switch off, emptying the claim and mapping changes also take the right from the people who are
  no longer in a mapped group (judged by the groups of their stored sessions; none stored means
  they lose it). Turning the switch off also removes the mappings to Instance admin. Back-channel
  logout and signing the person out everywhere shorten the time until the next sign-in.
- **A group-given admin cannot make the right outlast the group.** The aim is that when the
  provider takes the group away, the person's control ends. Only a local admin (one whose right
  does not come from a group) can: make or remove an admin (also for themselves), set the
  password of another person or send them a reset link (or deactivate or reactivate another
  admin), change the sign-in settings (the OIDC fields, the claim, this switch, the Google and
  GitHub fields), the mail settings and the public address (they decide where reset mails go),
  save the group mappings, join a board, transfer its ownership or open it to more people
  (members to instance or world, instance to world) on the Boards panel, invite people into a
  team they are no owner or admin of through a membership (listing and revoking invites stays
  theirs), release the name of a deleted board, and shorten the retention of the audit
  log (raising it is fine). They get 403 "only a local admin can ...". Everything else an admin
  does, they can: reading all admin pages, other people's storage limits, deactivating people
  who are no admin, archiving a board or making it less open. **Known limit:** they can still
  create accounts and teamless invites and change the registration mode; such an account is no admin and has no team or private-board membership, but
  it keeps what every account has: reading boards open to the instance or the world, and creating
  its own boards and teams. Asking for their password does not make
  the other rights safe, as it proves who they are, not that the right is theirs to keep.
- Each admin session is stamped with the person's own generation as well: when their right ends
  by any path (a sign-in without the group or with an unreadable claim, a change by hand), older
  sessions are never admin sessions again, whatever a later sign-in gives. A server whose own
  provider settings differ from those last recorded (a rolling change of the environment) gives
  and accepts no admin session.
- A group never changes an admin that someone made by hand, and a person who made a group-given
  admin an ordinary user (Users tab, "Remove admin") stays one for as long as the group still
  gives the right. Making a group-given admin an admin "by hand" in the Users tab keeps the right
  for good (it asks for the password).
- **There is always an admin that no provider can take away.** An admin made by a group does not
  count when Lanes checks that the last active admin is not removed or deactivated, so the last
  admin who is not group-given cannot be demoted or deactivated. A person who signs in only by SSO
  is not a way to recover the instance: keep one local admin with a password.
- The Users tab marks group-given admins ("admin via SSO"); `GET /api/me` has `is_admin_via_sso`, true only for the requester when their right comes from a group (the page hides what only a local admin may do). Every grant and every revocation is
  in the audit log: `oidc.groups_synced` with `admin: granted` or `revoked`, and `user.updated`
  with a `reason` when a switch took the right away.

### Google

Google is an OIDC provider with a fixed issuer, so only the client id and secret are set, in the
environment (`GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`) or in Server settings, tab Single
sign-on; the same rules as above apply (the environment wins per field, the secret is never
shown again, changing it needs your password, `PUBLIC_URL` is required). The authorized redirect
URI to register at Google is the same address as for the generic provider. To set it up:

1. Open the [Google Cloud Console, Credentials](https://console.cloud.google.com/apis/credentials)
   (APIs & Services, pick or create a project; newer consoles call this Google Auth Platform,
   Clients).
2. Set up the [OAuth consent screen](https://console.cloud.google.com/apis/credentials/consent):
   app name and your email; the scopes are `openid`, `email` and `profile`.
   Under Audience, Internal lets only your Google Workspace organization's accounts in and
   External any Google account. An External app starts in Testing (only listed test users can
   sign in, up to 100); publish it (Publish app, In production) to open it to everyone. With only
   these three scopes publishing needs no app verification; Google shows the app name and logo to
   everyone only after brand verification (Branding page), until then the consent screen names
   your domain. Who may then create an account in Lanes still follows the registration mode.
3. Create credentials, OAuth client ID, application type Web application.
4. Add `PUBLIC_URL/api/auth/oidc/callback` as an authorized redirect URI.
5. Copy the client ID and client secret into Lanes.

People who sign in
with Google get the same treatment as above: verified email only, an account with a password
needs the link in the profile.

### GitHub

GitHub is OAuth2, not OIDC; Lanes uses the authorization code flow with PKCE and reads the user's
numeric id and primary verified email. Set the client id and secret of an OAuth app in the
environment (`GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET`) or in Server settings, tab Single
sign-on, with the same rules as Google. To set up the OAuth app:

1. Open [GitHub, Settings, Developer settings, OAuth Apps](https://github.com/settings/developers)
   and choose New OAuth App (a GitHub App is not needed).
2. Homepage URL: your `PUBLIC_URL`; authorization callback URL:
   `PUBLIC_URL/api/auth/oidc/callback`.
3. Register the application and generate a new client secret.
4. Copy the client ID and client secret into Lanes.

Only a verified primary email creates or matches an account. GitHub cannot show that you are at the keyboard right now, so a GitHub sign-in never opens
"sudo mode" (the password prompt for sensitive changes) and cannot confirm your identity: such
actions ask for your password. An account made by a GitHub sign-in has no password, so choose
one with "Forgot password" (needs mail) or ask an admin to set one.

## Public URL and HTTPS

Set `PUBLIC_URL` to the address people type in the browser. Links in
mails start with it, and when it begins with `https://` the session cookie is marked `Secure`
(the browser then sends it over HTTPS only), so behind a TLS-terminating proxy you need nothing
else. The cookie flag follows the `PUBLIC_URL` of the environment, not the value an admin stores
in the server settings. The proxy must pass `X-Forwarded-For` and be listed in
`TRUSTED_PROXIES` (see below), and must not buffer or time out `GET /api/me/events`, the live
update stream, nor `/mcp/live`, whose answers stay open as well (see [mcp.md](mcp.md#live-updates-optional)).
Minimal examples for a proxy on the same host in front of `127.0.0.1:8000`, with
`PUBLIC_URL=https://lanes.example.com` and `TRUSTED_PROXIES=127.0.0.1/32,::1/128` set for Lanes
(a proxy on another host or in a container: list its address as the server sees it instead):

```nginx
server {
    listen 443 ssl;
    server_name lanes.example.com;
    # Lanes: PUBLIC_URL=https://lanes.example.com  TRUSTED_PROXIES=127.0.0.1/32,::1/128
    # ssl_certificate and ssl_certificate_key here
    client_max_body_size 25m;
    location / {
        proxy_pass http://127.0.0.1:8000;
        proxy_http_version 1.1;            # keepalive to Lanes and unbuffered streaming need 1.1
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

The `location /` above already carries the event stream and `/mcp/live`. A proxy that routes
`/mcp` on its own needs the same for `/mcp/live`, an exact match of its own (the shipped
`deploy/nginx.conf` has it): no buffering of the response or the request, a long read timeout
(a listen is idle between updates), and the `Authorization`, `Mcp-Protocol-Version` and
`Mcp-Method` headers passed on, which nginx does by default.

```nginx
    location = /mcp/live {
        client_max_body_size 4m;
        proxy_request_buffering off;
        proxy_pass http://127.0.0.1:8000;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
```

```
# Caddy (Caddyfile): certificates and HTTP/2 come for free.
# Lanes: PUBLIC_URL=https://lanes.example.com  TRUSTED_PROXIES=127.0.0.1/32,::1/128
lanes.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

```yaml
# Traefik (dynamic configuration). Lanes: PUBLIC_URL=https://lanes.example.com
# TRUSTED_PROXIES=<address Traefik connects from, e.g. 127.0.0.1/32 or its container address>
http:
  routers:
    lanes: { rule: Host(`lanes.example.com`), service: lanes, tls: { certResolver: letsencrypt } }
  services:
    lanes: { loadBalancer: { servers: [{ url: "http://127.0.0.1:8000" }] } }
```

**Serving HTTPS yourself.** Without a reverse proxy, `lanes serve --tls-self-signed` (or
`TLS_SELF_SIGNED=true`) answers HTTPS on `LISTEN_ADDR`. The certificate names `localhost`,
`127.0.0.1`, `::1` and the host of `PUBLIC_URL`; set `PUBLIC_URL` to the address people use,
or the browser also complains about the name. It is made on the first start and kept in the
`tls` folder of `ATTACHMENTS_DIR`, so the browser's exception survives restarts; it is renewed
30 days before it expires (certificates last a year) and made again when the host changes.
For a certificate browsers trust, pass `--tls-cert` and `--tls-key` (PEM files, read at start,
restart to renew) instead; the two ways exclude each other. Serving TLS gives HTTP/2 (browsers
then use one connection for all requests and event streams) and makes the session cookie
`Secure`. The pod and compose setups keep serving plain HTTP behind nginx and are unchanged.
HTTPS and plain HTTP are not served on the same port.

**Push notifications** need an `https://` `PUBLIC_URL`, see [Push notifications](#push-notifications).

**Desktop notifications** (profile, Notifications) need HTTPS or `localhost`: browsers offer the
Notification API and Web Locks to secure pages only. A self-signed certificate works once the
browser accepts it; over plain HTTP on another host the setting says it is unavailable.

## Access logs

The web container's nginx logs one line per request: client address, time, method and path,
status, bytes and user agent. It leaves out the query string and the referrer, because they
carry secrets: the password reset link (`/reset-password?token=...`), the links of mail copies
(`/settings/preferences?confirm-mail=...`, `/unsubscribe?token=...`) and the invite link
(`/register?invite=...`) hold a secret that anyone reading the logs could use. The path of
`/api/invites/<secret>` is logged as `/api/invites/REDACTED`. The format is `lanes` in
`deploy/nginx.conf`. Pages also send `Referrer-Policy: same-origin`, so no other site receives
those links as a referrer. The Go server logs routes (`GET /api/cards/{id}`), never paths with
ids, and link previews only by host.

**A reverse proxy in front** (Traefik, Caddy, another nginx) logs the full URL by default, and
that log is yours to protect. Configure it the same way: no query string, no `Referer` header,
and the last segment of `/api/invites/*` redacted (the `map` and `log_format` at the top of
`deploy/nginx.conf` do this for nginx; see your proxy's documentation for log filters). Where
that is not possible, keep those logs short-lived and readable by administrators only.
nginx's own `error_log` is not covered by the format: on an upstream failure it still writes the
request line and the referrer. Keep container logs short-lived.

## Client address and Trello import

**Client address.** Rate limits and the request log count clients by address. nginx adds the
address it sees to `X-Forwarded-For`; behind another reverse proxy (Traefik, Caddy, ...) that
address is the proxy's, so all users would share one limit. `TRUSTED_PROXIES` lists the
addresses and CIDR ranges whose `X-Forwarded-For` the server believes. It walks the header from
the right and skips trusted proxies; the first other address is the client. A peer that is not
listed cannot choose its client address with its own header, and nothing is trusted by default.
The nginx of the deployment must be listed, so each deployment sets it for you:

- **pod**: `deploy/pod.yaml` sets `TRUSTED_PROXIES=127.0.0.1/32,::1/128`, the pod's own nginx.
  Setting the variable replaces that default, so keep both loopback entries and add the proxy after them.
- **compose**: `docker-compose.yml` puts the fixed address of the `web` container first and
  appends your `TRUSTED_PROXIES`.
- **standalone binary**: list the proxy in front of it.

The value to add is the address the outer proxy has as nginx sees it, which is the address on the
network it shares with `web`. For Traefik, Traefik must join that network. In compose that is the
compose network (`10.254.77.0/24`, change it in the file if it clashes), and your `.env` gets:

```
TRUSTED_PROXIES=10.254.77.5
```

For the pod, edit `value` of `TRUSTED_PROXIES` in `deploy/pod.yaml`:
`127.0.0.1/32,::1/128,192.168.1.10`. Without the entry, the address of the proxy is the client.
Never list a range that clients themselves can connect from. `docker network inspect` shows the
address of the proxy container.

Each session also keeps the client address of its sign-in and of its last use, which the
person sees on their own list of sessions (a lead for "was that me?"). They are right only while
`TRUSTED_PROXIES` is right: behind a proxy that is not listed, every session shows the proxy's
address. The address, like the rest of a session row, is deleted when the session ends; an
hourly job also deletes the sessions that expired more than a day ago, which a quiet instance
would otherwise keep until the next login. "Last used" is written at most once per 5 minutes per
session, so it is precise to about that.

**Sessions and push.** A person sees their sessions on Settings, Security and can end the others
(it needs the password confirmed, like creating a token). They keep at most 100 live sessions: the
101st sign-in ends the one used longest ago. A push subscription belongs to the session that made
it: **push on a device stops when its session ends or expires** (30 days, fixed) and starts again
at the next visit, when the app subscribes again. Subscriptions from before this existed have no
session; "sign out all other devices" removes them too.

**Personal data export.** Settings, Security has a "Personal data export" block with
"Download my data" (`POST /api/me/export`), which gives a person what Lanes stores
about them: one JSON file (`lanes-export-<date>.json`, format `lanes-personal-export`, version 1).
It holds the account and settings, linked logins (provider and email, no subject), push devices
(label and times, never the endpoint or keys), the person's teams and board memberships with their
own role, the comments and chat messages they wrote on boards and channels they can read now,
their notifications (kind, ids and times, no text), the audit log rows about their account (an
allow-list; other people's names, emails and ids are left out), their API tokens (name, scope and
dates, never the secret) and their live sessions. It is not a board export: boards, cards,
attachments and the personal inbox are not in it, and nobody else's data is. It needs the password
(sudo mode) and a login session; an API token cannot ask for it. Each person may start 3 per hour
and one at a time, the server runs 2 at once and lets 4 more wait 10 seconds, the queries have 60
seconds and the whole download 2 minutes (a client that stops reading loses its place then). A
section stops at 100,000 rows (5,000 for the audit log) and says so (`<section>_truncated`,
`meta.truncated`); a file over 64 MiB fails instead of being cut. The last member of a good file is
`meta` with `"complete": true`; a download without it was cut and must be discarded (the page
checks it and does not save such a file). Every export is in the audit log (`account.export_started`, `account.exported` and the
others), also the refused ones. The limits are constants, no settings; the state is in memory. The
file is not encrypted and holds personal data and the text of the person's comments: keep it like a
password.

**Trello account import.** With `TRELLO_API_KEY` (or the key in the server settings) people connect
their Trello account on "Import from Trello" and choose boards; without a key they paste their
own key and token; the page walks them through it ("Get a token" opens Trello's authorize page
for the pasted key). To get a key, create a Power-Up at trello.com/power-ups/admin, add the
address Lanes is served from as an allowed origin and copy its API key. The server calls
`api.trello.com` (and `trello-backgrounds.s3.amazonaws.com` and `images.unsplash.com` for board
photos) only. Tokens are kept encrypted for at most an hour and deleted when the import ends; the
encryption key is generated on first use and stored in the `server_settings` table. Attachment
files and board background photos are downloaded within the upload limit (`MAX_UPLOAD_MB`). The
import limits (two imports at a time, five starts per user and hour, 2 GiB of downloads per
import and 20 GiB per day) are
constants and assume one server process; the queue and the rate limit are kept in memory.

`-v` / `-vv` give more log output (the pod runs the server with `-vv`). The default level is
error; from `-vv` (info) on, every API request is logged once it is answered with its route
pattern (`GET /api/cards/{id}`, never the path with its ids), status and duration. `lanes migrate` only
applies the database migrations. `lanes mcp` is a client of the API and needs no database. The server
also serves MCP over HTTP at `/mcp` (bearer token); see [mcp.md](mcp.md).

## Metrics

`GET /metrics` serves Prometheus metrics once `METRICS_TOKEN` is set (use a long random value,
for example `openssl rand -hex 32`); the token goes in an `Authorization: Bearer` header. It
answers 404 without a token, so a server nobody scrapes shows nothing, and 401 for a wrong one.
Scrape config:

```yaml
scrape_configs:
  - job_name: lanes
    scheme: https
    metrics_path: /metrics
    authorization:
      credentials: <the METRICS_TOKEN value>   # or credentials_file: /etc/prometheus/lanes-token
    static_configs:
      - targets: ["lanes.example.com"]
```

The series (all `lanes_` except the Go and process ones):

| Series | Meaning |
|--------|---------|
| `lanes_http_requests_total{route,method,status}` | Answered requests; `route` is the route pattern (`GET /api/boards/{id}`), never the path |
| `lanes_http_request_duration_seconds{route,method}` | Histogram of the time to answer |
| `lanes_http_requests_in_flight` | Requests being answered, live streams included |
| `lanes_event_streams_open` | Open live event streams (Server-Sent Events) |
| `lanes_overview_frames_total{topic}` | Frames sent by the overview live streams (home and team boards pages, cards page); `topic` is `boards` or `cards` |
| `lanes_overview_reloads_total{topic}` | Loads of the boards an overview stream follows, made after a hint that the user may have gained a board or an event that can take one away; at most one per stream and second |
| `lanes_db_pool_*` | Database pool: connections by state, maximum, takes, waits, wait time |
| `lanes_job_runs_total{job,result}` | Runs of the notification jobs, the list clean-up, link preview fetches and Trello imports (`ok`, `error`, or the import's final status) |
| `lanes_notification_deliveries_total{channel,outcome}` | Notifications sent outside the app: `channel` is `push` (or `mail`), `outcome` is `sent`, `failed` or `dropped` |
| `lanes_logins_total{method,outcome}` | Sign-in attempts: `method` is `password` or `oidc`, `outcome` is `success` or `failure` (a wrong password, an unknown address, a deactivated account, a refused provider answer); attempts the rate limit refused are not counted, and nothing typed is ever a label |
| `lanes_users_seen{window}` | People who made an authenticated request in the last `7d` or `30d` (`users.last_active_at`, written at most every 5 minutes per person); deactivated accounts and bots are not counted |
| `lanes_users{state}`, `lanes_boards`, `lanes_cards`, `lanes_file_bytes`, `lanes_database_bytes` | Instance counts and sizes, read from the database at most every 30 seconds; `lanes_users` counts people only (bots are not counted), the others count everything, bots' boards and files included |
| `lanes_build_info{version,commit}` | The running build, value 1 |
| `go_*`, `process_*` | Go runtime and process statistics |

## Deployment

- **podman pod** (`make up`): `deploy/pod.yaml` runs Postgres, the server and nginx in one pod;
  only nginx publishes port 8080. Data lives in the podman volume `lanes-pgdata`. Backup, restore and upgrades: [operations.md](operations.md).
- **compose**: `docker compose up -d` pulls `ghcr.io/gentoomaniac/lanes-{server,web}:${LANES_VERSION}`
  (see [ci.md](ci.md)); the default is the latest release, and one
  `LANES_VERSION` value pins both images (upgrades: [operations.md](operations.md)).
  `docker compose up -d --build` builds them from the checkout. Settings
  come from the environment or an `.env` file: `LANES_VERSION`, `LANES_PORT` (default 8080),
  `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` (default `lanes`), `COOKIE_SECURE`,
  `REGISTRATION_MODE` (empty: falls back to `REGISTRATION_OPEN`, then `open`), `TRUSTED_PROXIES`
  (added to the web container's fixed address, `10.254.77.10` in the subnet `10.254.77.0/24`,
  which `docker-compose.yml` pins so that the server trusts nginx). Set a real `POSTGRES_PASSWORD` before the first start and
  `COOKIE_SECURE=true` behind HTTPS. Data lives in the named volume `pgdata`.
- **Kubernetes** (no manifests yet): run the two images as two Deployments with a Service each
  (the web one is the entry point; `LANES_SERVER_ADDR` points nginx at the server's Service), plus
  PostgreSQL. The server keeps one replica (it runs as one process, see "Scale target" in
  [design.md](design.md#scale-target)), listens on its default `LISTEN_ADDR` `:8000` (not the
  pod's `127.0.0.1:8000`), and its file store needs a persistent volume. `TRUSTED_PROXIES` must
  name the addresses nginx connects from.
- **Version**: instance admins see the running version and commit at the bottom of the
  General tab of the server settings (`version` and `commit` in `GET /api/admin/settings`; not
  in the public health check). The release images and goreleaser binaries carry the tag; `make
  images` uses `git describe`; compose builds take `LANES_VERSION` and `LANES_COMMIT` from the
  environment; a plain `go build` reports a development build.
- **Files volume**: the server stores uploads in `ATTACHMENTS_DIR`. The pod mounts the host
  directory `~/.local/share/lanes/files` there (`DirectoryOrCreate`). The image runs as user
  65532, which rootless podman maps to a sub-uid that cannot write to a directory owned by the
  host user, so `make up` creates the directory and runs
  `podman unshare chown 65532:65532` on it (idempotent; `FILES_DIR` in the `Makefile` has to
  equal the `hostPath` in `deploy/pod.yaml`). Compose mounts the named volume `files`; the
  image's directory belongs to 65532, so a new named volume is writable. For a bind mount
  instead, make the host directory belong to uid 65532.
- **nginx** proxies to `LANES_SERVER_ADDR` (default `127.0.0.1:8000`, the pod; compose sets
  `server:8000`). Restart `web` after recreating `server` in compose. It allows request bodies
  of 1025 MB (`client_max_body_size`: the largest upload limit an admin can set plus the form
  overhead); the server enforces the actual limit.
