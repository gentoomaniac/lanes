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
