# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

1. **Attachment size limit.** Default 25 MB per file, configurable in server settings. OK?
2. **Attachment directory on the host.** Default `~/.local/share/lanes/files` bind-mounted into
   the server container. Another path?
3. **Hostname / proxy.** Which hostname, and which reverse proxy (or TLS in nginx with which
   certificate)? Until then the app stays on plain HTTP port 8080.
4. **OIDC provider.** Which identity provider (Authelia, Keycloak, Authentik, Google, ...)?
   Built generic (any OIDC issuer) until told.
5. **SMTP server.** Host, port, sender address? Built configurable until told.
6. **Unmapped Trello members.** A Trello member not mapped to a Lanes user is dropped from
   cards; only their comments keep an "Originally by" note. Keep them some other way?
7. **Blocked by a card you can't see.** If a card is blocked by a card on a board you have no
   access to, it does not show as Blocked for you (default: keeps the other board private, but
   a card can look free to start when it isn't). Show it as Blocked instead, which reveals when
   the hidden card is done?
8. **Deleting a global link type.** A global link type can be deleted while boards have their
   own types with the same name (default: yes). OK?
