# Lanes

A self-hosted kanban board app in the style of Trello: teams, personal and shared boards,
lists (lanes) and cards with drag and drop, labels, checklists, comments, due dates and themes.
Go backend, PostgreSQL, React frontend, all in one podman pod behind nginx.

- Research: [docs/research.md](docs/research.md)
- Design and decisions: [docs/design.md](docs/design.md)
- Open questions: [QUESTIONS.md](QUESTIONS.md)
- Task queue: [TASKS.md](TASKS.md)

## Run

Needs podman. `make up` builds and starts everything, then open `http://<this host>:8080`.
The first account you register becomes the instance admin. `make down` stops it (data is kept
in the podman volume `lanes-pgdata`).
