# noodle_tracker

Two markdown notes per module: **mine** - what I can do in that subject and what
I cannot - and **ai**, what an agent concluded from working with me. Plus one set
of **rules** that holds for all of them: how I want this handled. Nothing else:
no scores, no history, no exam dates.

Go, SQLite, one file per concern. REST under `/api`, MCP under `/mcp`, and a page
that only shows the notes. Behind one password: without it nothing is readable,
not on the page and not over MCP. Independent of everything else.

## Run

```
cd backend && TRACKER_TOKEN=change-me go run .
```

| variable | default | |
|---|---|---|
| `TRACKER_TOKEN` | – (required) | what agents and scripts call with |
| `TRACKER_PASSWORD` | the token | opens the page, and unlocks an agent's MCP session |
| `TRACKER_ADDR` | `127.0.0.1:19081` | |
| `TRACKER_DATA_DIR` | `./data` | holds `tracker.db` |
| `TRACKER_FRONTEND_DIR` | `../frontend` | the page; without it `/` just names the service |
| `TZ` | `Europe/Berlin` | in the image |

**Nothing is readable without the password or the token.** Every call under
`/api` carries `Authorization: Bearer <token>` or the session cookie
`POST /api/login` sets from the password; only the page's own files and
`/healthz` are open, because the page is a password prompt until it gets one.

Over MCP the password is asked a second time, inside the session: a request
without a token gets the two reading tools and the token adds the writing one,
but every one of them refuses until the session calls `unlock` with the
password. An agent has to ask the user for it. One unlock holds for two hours,
five wrong tries shut the door for fifteen minutes, and it is kept in the
database, so a restart neither forgets it nor hands one out. A connection
somebody adds therefore does nothing on its own.

## The page

`frontend/` is three files - html, css, a little javascript - served at `/`. It
lists the rules and, per module, the two notes; a click shows one. It asks for
the password first and keeps the session in a cookie. **Reading only**: nothing
on it writes. Markdown is
rendered for headings, bullets, bold and inline code, after escaping, which is
why no note can bring markup of its own.

## REST

| | | |
|---|---|---|
| `POST` | `/api/login` | `{"password": "…"}` → `{"ok": true}`, sets the cookie |
| `POST` | `/api/logout` | clears the cookie |
| `GET` | `/api/rules` | the rules that hold for every module |
| `PUT` | `/api/rules` | `{"markdown": "…"}` |
| `GET` | `/api/modules` | every module with when each note was written and how long it is |
| `GET` | `/api/modules/{module}` | both notes; a note that does not exist comes back empty |
| `GET` | `/api/modules/{module}/{kind}` | one note, 404 when it was never written |
| `PUT` | `/api/modules/{module}/{kind}` | `{"markdown": "…"}`, replaces that note |
| `DELETE` | `/api/modules/{module}` | drops the module with both notes |
| `GET` | `/healthz` | |

`kind` is `mine` or `ai`. A module exists as soon as it has a note - nothing to
create first - and its name is matched without case, so `Analysis` and
`analysis` are the same subject; the spelling it was first written with is the
one it keeps.

```
curl -H "Authorization: Bearer $TRACKER_TOKEN" \
  https://tracker.example.com/api/modules/Analysis

curl -X PUT -H "Authorization: Bearer $TRACKER_TOKEN" \
  -d '{"markdown":"# Sitzt\n- Ableitungen\n\n# Sitzt nicht\n- Reihen"}' \
  https://tracker.example.com/api/modules/Analysis/mine
```

## MCP

```
claude mcp add --transport http tracker https://tracker.example.com/mcp \
  --header "Authorization: Bearer $TRACKER_TOKEN"
```

| tool | | |
|---|---|---|
| `unlock` | gate | open the session with the password; nothing else answers first |
| `get_rules` | read | the rules, which a client is told to read first |
| `list_modules` | read | the modules that have notes |
| `get_notes` | read | both notes of a module |
| `set_notes` | write | replace one note (`kind` `mine` or `ai`) |
| `set_rules` | write | replace the rules |

The server tells a client on connect to unlock first - with the password the
user hands over, never one guessed or read out of a file - and then to read
`get_rules` and to follow it,
because that document is the user's instruction and wins over anything the agent
would do by default. Then: `mine` belongs to the user and is only written with
text they hand over, `ai` is the agent's own assessment, and since writing
replaces a note, the agent reads it first and sends it back whole.

## Deploy

Coolify, same shape as its sibling: `compose.coolify.yml` builds the image and
puts a Cloudflare tunnel in front of it, with a named volume for `/data` and no
published host port. Set `TRACKER_TOKEN` and `CLOUDFLARE_TUNNEL_TOKEN` in the
resource's environment, and `TRACKER_PASSWORD` as well if the page is to have a
password of its own instead of the token.

The tunnel has to be **its own**, with one public hostname pointing at
`http://tracker:19081`. A tunnel that already runs in another stack cannot be
reused by adding a route to it: its cloudflared container sits on that stack's
network and cannot resolve this service. The other way round works - publish
`19081` on the host and point an existing tunnel at `http://<host-ip>:19081` -
but then the port is open on the LAN.

## Tests

```
cd backend && go test ./...
```
