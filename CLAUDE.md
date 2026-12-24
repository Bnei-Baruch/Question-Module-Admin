# CLAUDE.md

Questions from Galaxy, the mobile app and kli.one, and the admin where operators sort them.

## Commands

```bash
npm start                          # admin on :3000, proxies /api to :2200
npm run build                      # admin into dist/
cd backend && go run .             # service on :2200 (STATIC_DIR=../dist to serve the admin)
cd backend && go test -race ./...  # needs nothing installed, the broker is in-process
cd backend && QST_TEST_MQTT_URL=tcp://host:1883 go test -v -run TestRealBroker .  # against a real EMQX, in qst-test/#
npm run docker:build
```

Settings are environment variables, see `.env.example`.

## Service (`backend/`, Go)

There is no database. A question is a retained MQTT message in `questions/<event>/<id>`; an empty
message deletes it. The service is the only writer and keeps a copy in memory (`store.go`): it loads
it from the broker on start and publishes everything again after a reconnect. Questions live 24 hours.

All `/api` routes need `Authorization: Bearer <Keycloak access token>` (`auth.go`) of an account with the role
`gxy_user` (`USER_ROLES`), it is given after approval; others get 403. The author's id
and name are taken from the token, `serialUserId` and `user.name` in the body are ignored.

- `POST /api/ask`, `POST /api/feed` are used by galaxy3, GalaxyRN and vh-dash. Keep their format.
- `POST /api/getQuestions`, `POST /api/questionAction`, `GET /api/config`, `GET /api/live` are for the
  admin and need one of `ADMIN_ROLES`, if it is set.
- `event` in the body is optional, the default is the first of `EVENTS`.

A question is saved first and translated to Hebrew after that; until then the translation is the
original text.

## Admin (`src/`, React + Redux)

`src/utils/live.js` reads `/api/live`: the list, then every change of it as a line of JSON. The browser
never talks to the broker, changes go through `/api/questionAction`. Pages: `/orginaizer`, `/speaker`, `/rav`.
Render question text only as plain text, it comes from users.

## Deploy

The service runs on `5.39.22.198`; `qst.kab.sh` is only a proxy to it.

From a computer: `deploy/deploy.sh root@host`, settings are taken from `backend/.env`. It tries the new
service next to the running one, makes a backup in `/root/qst-backups` and rolls back if the start fails.
`deploy/deploy.sh root@host rollback` returns the previous state.

A push to `main` runs `.github/workflows/deploy.yml`: tests, build, copy to `/opt/qst-admin`, restart of
`qst.server.service`. The unit is `deploy/qst.server.service`, it is installed by hand once.
