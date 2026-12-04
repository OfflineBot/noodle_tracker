package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// routes is the whole HTTP surface: the notes as JSON, MCP at /mcp, and the
// page if one lies in frontendDir.
func routes(db *sql.DB, token, password, frontendDir string) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})

	// Where the page hands in its password and gets a session that may read and
	// write. The token works here too, for a client that holds that instead.
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
			Token    string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid body"))
			return
		}
		given := body.Password
		if given == "" {
			given = body.Token
		}
		switch {
		case sameSecret(given, password):
			setSession(w, r, sessionToken(password))
		case sameSecret(given, token):
			setSession(w, r, token)
		default:
			fail(w, http.StatusUnauthorized, errors.New("wrong password"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/rules", func(w http.ResponseWriter, r *http.Request) {
		current, err := rules(db)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, current)
	})

	mux.HandleFunc("PUT /api/rules", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Markdown string `json:"markdown"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid body"))
			return
		}
		if err := putRules(db, body.Markdown); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		current, err := rules(db)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, current)
	})

	mux.HandleFunc("GET /api/modules", func(w http.ResponseWriter, r *http.Request) {
		list, err := modules(db)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		if list == nil {
			list = []Module{}
		}
		writeJSON(w, http.StatusOK, list)
	})

	mux.HandleFunc("GET /api/modules/{module}", func(w http.ResponseWriter, r *http.Request) {
		mine, ai, err := both(db, r.PathValue("module"))
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"module": mine.Module, "mine": mine, "ai": ai,
		})
	})

	mux.HandleFunc("GET /api/modules/{module}/{kind}", func(w http.ResponseWriter, r *http.Request) {
		note, err := get(db, r.PathValue("module"), r.PathValue("kind"))
		switch {
		case errors.Is(err, ErrNotFound):
			fail(w, http.StatusNotFound, err)
		case err != nil:
			fail(w, http.StatusBadRequest, err)
		default:
			writeJSON(w, http.StatusOK, note)
		}
	})

	mux.HandleFunc("PUT /api/modules/{module}/{kind}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Markdown string `json:"markdown"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid body"))
			return
		}
		if err := put(db, r.PathValue("module"), r.PathValue("kind"), body.Markdown); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		note, err := get(db, r.PathValue("module"), r.PathValue("kind"))
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, note)
	})

	mux.HandleFunc("DELETE /api/modules/{module}", func(w http.ResponseWriter, r *http.Request) {
		err := remove(db, r.PathValue("module"))
		switch {
		case errors.Is(err, ErrNotFound):
			fail(w, http.StatusNotFound, err)
		case err != nil:
			fail(w, http.StatusInternalServerError, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})

	mux.Handle("/mcp", mcpHandler(db, token, password))
	serveFrontend(mux, frontendDir)

	return guard(token, password, mux)
}

// serveFrontend hands out the page that shows the notes. The page itself is a
// password prompt until one is typed; what it then reads goes through the API,
// which asks for that password.
func serveFrontend(mux *http.ServeMux, dir string) {
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		// A plain "/" and not "GET /": a method bound pattern would clash with
		// /mcp, which takes every method.
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{
				"service": "noodle_tracker", "api": "/api", "mcp": "/mcp",
			})
		})
		return
	}
	mux.Handle("/", http.FileServer(http.Dir(dir)))
}

// sessionCookie carries the session the page's password opens, so the page can
// read without putting a secret into its own javascript.
const sessionCookie = "tracker_session"

// guard asks for a credential on everything the notes travel through - reading
// included, because the notes are nobody else's business. The page and its
// files stay open: they hold nothing, and one of them is the password prompt.
// /mcp decides for itself, where the unlock tool takes the place of this.
func guard(token, password string, next http.Handler) http.Handler {
	session := sessionToken(password)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/mcp", r.URL.Path == "/healthz",
			r.URL.Path == "/api/login", r.URL.Path == "/api/logout",
			!strings.HasPrefix(r.URL.Path, "/api/"):
			next.ServeHTTP(w, r)
			return
		}
		given := bearer(r)
		if given == "" {
			if cookie, err := r.Cookie(sessionCookie); err == nil {
				given = cookie.Value
			}
		}
		if sameSecret(given, token) || sameSecret(given, session) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="noodle_tracker"`)
		fail(w, http.StatusUnauthorized, errors.New("password or token required"))
	})
}

// setSession keeps the session in a cookie, so the page carries it by itself on
// every call it makes.
func setSession(w http.ResponseWriter, r *http.Request, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(30 * 24 * time.Hour),
	})
}

// sessionToken is what the cookie holds: derived from the password, so the
// password itself never travels back to the page.
func sessionToken(password string) string {
	sum := sha256.Sum256([]byte("session/" + password))
	return hex.EncodeToString(sum[:])
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// sameSecret compares in constant time, so the token cannot be guessed by
// timing the answers.
func sameSecret(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return a != "" && subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
