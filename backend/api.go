package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// routes is the whole HTTP surface: the notes as JSON, and MCP at /mcp.
func routes(db *sql.DB, token string) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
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

	mux.Handle("/mcp", mcpHandler(db, token))

	return guard(token, mux)
}

// guard leaves reading open and asks for the token on everything that writes,
// the same rule the MCP side follows.
func guard(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /mcp decides for itself: without a token it answers with the reading
		// tools only.
		if r.URL.Path == "/mcp" || r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if !sameSecret(bearer(r), token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="noodle_tracker"`)
			fail(w, http.StatusUnauthorized, errors.New("token required"))
			return
		}
		next.ServeHTTP(w, r)
	})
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
