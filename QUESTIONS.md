# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to [docs/design.md](docs/design.md).

1. **Name.** Working name "Lanes" (no Trello name or logo in the UI). Want another name?
2. **Port.** The app listens on `0.0.0.0:8080` for the LAN. Another port, or a hostname / TLS
   (e.g. behind an existing reverse proxy)?
3. **Frontend stack.** React + TypeScript + Vite with `@hello-pangea/dnd`. Prefer Svelte, Vue or
   something else?
4. **Login.** Local email + password accounts. Need OIDC/SSO (Authelia, Keycloak, Google, ...)
   or LDAP later?
5. **Registration.** Open sign-up; the first user becomes instance admin. Should sign-up be
   invite-only instead?
6. **Email.** No mail sending (no SMTP), so no email invites, password reset by mail or
   notification mails. Is there an SMTP server to use?
7. **Public boards.** Supported as read-only for anyone with the link, including logged-out
   visitors. Keep that, or LAN users only?
8. **Board photos.** Board backgrounds are colours and gradients only; photo upload is under
   "Later" in TASKS.md. Attachments are now planned, see 17.
9. **Priorities.** The order in [TASKS.md](TASKS.md) follows your requests: search and
   filters, chat, card links, activity and notifications, attachments and the new card view.
10. **Repo hosting and pushing.** The repo has no remote yet. Push to
    `github.com/gentoomaniac/trello` (the Go module path assumes that)? Until told, nothing is
    pushed.
11. **Parallel work.** Tasks run one at a time (your workflow rule). Backend and frontend could
    run in parallel against the API contract in the design doc to get there faster. Want that?
12. **Chat channels.** Defaults: one channel per team, one per board (its members), and direct
    messages between two people. No free-form channels yet. Want group channels or fewer kinds?
13. **Chat placement and order.** Collapsed rail on the right of every page; the open panel
    pushes the content aside instead of covering it. Chat is queued after archive/search and
    before activity/notifications. Should it come first?
14. **Chat editing.** Own messages can be edited and deleted (shown as "edited" / "deleted");
    no reactions, attachments or typing indicators yet. Want any of those?
15. **Card link types.** Editable, instance-wide, managed by instance admins; seeded with
    blocks / is blocked by and relates to. Should team or board admins be able to define their own
    types too? Parent / sub-task (with roll-up) would be a separate feature, wanted?
16. **When is a card done?** In a list flagged "Done list", archived, or due date marked complete.
    Want a real status field per card instead (more Jira-like, e.g. To do / In progress / Done)?
17. **Attachments storage and limits.** Podman volume `lanes-files`, 25 MB per file, any type.
    Different limit, or S3/MinIO?
