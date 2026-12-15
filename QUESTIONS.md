# Open questions

Asked while building; each has the default taken so work isn't blocked. Answered questions move
to "User decisions" in [docs/design.md](docs/design.md).

1. **Board photos.** Board backgrounds are colours and gradients only; photo upload is under
   "Later" in TASKS.md. Wanted sooner?
2. **Attachments storage and limits.** Podman volume `lanes-files`, 25 MB per file, any type.
   Different limit, or S3/MinIO?
3. **Public boards in search.** Global search only covers boards you belong to (explicit or via
   team), not other people's public boards, so search can't list every public board. Include
   them?
4. **Login, email, public boards, access** (not answered in the 2026-12-15 form, defaults kept):
   local accounts only, no SMTP, public boards stay readable without login, plain HTTP on port
   8080. Change any?
