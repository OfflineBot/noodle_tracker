package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testDB(t *testing.T) *testServer {
	t.Helper()
	db, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &testServer{t: t, server: httptest.NewServer(routes(db, "secret", "pw", t.TempDir()))}
	// Every tool refuses until a session unlocks this with the password; the
	// tests about that door do it themselves, the rest want it open.
	s.mcp("", `{"jsonrpc":"2.0","id":99,"method":"tools/call","params":
		{"name":"unlock","arguments":{"password":"pw"}}}`)
	return s
}

type testServer struct {
	t      *testing.T
	server *httptest.Server
}

func (s *testServer) call(method, path, token, body string) (int, []byte) {
	s.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request, err := http.NewRequest(method, s.server.URL+path, reader)
	if err != nil {
		s.t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.server.Client().Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return response.StatusCode, raw
}

// session calls the way the page does: with the cookie the login set, not with
// a token.
func (s *testServer) session(method, path string) (int, []byte) {
	s.t.Helper()
	request, err := http.NewRequest(method, s.server.URL+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionToken("pw")})
	response, err := s.server.Client().Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return response.StatusCode, raw
}

func (s *testServer) mcp(token, body string) map[string]any {
	s.t.Helper()
	request, err := http.NewRequest(http.MethodPost, s.server.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := s.server.Client().Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(response.Body).Decode(&out); err != nil {
		s.t.Fatalf("mcp body: %v", err)
	}
	return out
}

// The two notes of a module are written and read back, and nothing else.
func TestNotesRoundTrip(t *testing.T) {
	s := testDB(t)

	status, raw := s.call(http.MethodPut, "/api/modules/Analysis/mine", "secret",
		`{"markdown":"# Kann\n- Ableitungen\n\n# Kann nicht\n- Reihen"}`)
	if status != http.StatusOK {
		t.Fatalf("write mine = %d %s", status, raw)
	}
	if status, raw = s.call(http.MethodPut, "/api/modules/Analysis/ai", "secret",
		`{"markdown":"Reihen dreimal falsch, Ableitungen sicher."}`); status != http.StatusOK {
		t.Fatalf("write ai = %d %s", status, raw)
	}

	status, raw = s.call(http.MethodGet, "/api/modules/analysis", "secret", "")
	if status != http.StatusOK {
		t.Fatalf("read = %d %s", status, raw)
	}
	var out struct {
		Module string `json:"module"`
		Mine   Note   `json:"mine"`
		AI     Note   `json:"ai"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Mine.Markdown, "Ableitungen") || !strings.Contains(out.AI.Markdown, "Reihen") {
		t.Fatalf("notes = %+v", out)
	}
	if out.Mine.UpdatedAt == "" {
		t.Fatal("a written note carries its time")
	}

	// Writing again replaces that note and leaves the other one alone.
	if status, _ = s.call(http.MethodPut, "/api/modules/Analysis/ai", "secret",
		`{"markdown":"Reihen sitzen jetzt."}`); status != http.StatusOK {
		t.Fatalf("second write = %d", status)
	}
	_, raw = s.call(http.MethodGet, "/api/modules/Analysis", "secret", "")
	json.Unmarshal(raw, &out)
	if out.AI.Markdown != "Reihen sitzen jetzt." || !strings.Contains(out.Mine.Markdown, "Ableitungen") {
		t.Fatalf("after the second write = %+v", out)
	}
}

// A module that has no notes yet answers with two empty ones instead of a 404,
// so a caller can always ask.
func TestUnknownModuleIsEmptyNotMissing(t *testing.T) {
	s := testDB(t)
	status, raw := s.call(http.MethodGet, "/api/modules/Statistik", "secret", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d %s", status, raw)
	}
	if !strings.Contains(string(raw), `"markdown":""`) {
		t.Fatalf("body = %s", raw)
	}
	if status, _ = s.call(http.MethodGet, "/api/modules/Statistik/mine", "secret", ""); status != http.StatusNotFound {
		t.Fatalf("a single missing note is a 404, got %d", status)
	}
}

func TestListingAndDelete(t *testing.T) {
	s := testDB(t)
	s.call(http.MethodPut, "/api/modules/Analysis/mine", "secret", `{"markdown":"abc"}`)
	s.call(http.MethodPut, "/api/modules/Statistik/ai", "secret", `{"markdown":"de"}`)

	status, raw := s.call(http.MethodGet, "/api/modules", "secret", "")
	if status != http.StatusOK {
		t.Fatalf("list = %d %s", status, raw)
	}
	var list []Module
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	if list[0].Module != "Analysis" || list[0].MineChars != 3 || list[0].AIAt != "" {
		t.Fatalf("first = %+v", list[0])
	}

	if status, _ = s.call(http.MethodDelete, "/api/modules/Analysis", "secret", ""); status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
	_, raw = s.call(http.MethodGet, "/api/modules", "secret", "")
	json.Unmarshal(raw, &list)
	if len(list) != 1 || list[0].Module != "Statistik" {
		t.Fatalf("after delete = %+v", list)
	}
}

// The notes are nobody else's business: without the password or the token not
// even a listing comes out. The page itself stays reachable, because it is the
// password prompt.
func TestNothingIsReadableWithoutTheCredential(t *testing.T) {
	s := testDB(t)
	for _, path := range []string{"/api/modules", "/api/rules", "/api/modules/Analysis"} {
		if status, _ := s.call(http.MethodGet, path, "", ""); status != http.StatusUnauthorized {
			t.Fatalf("reading %s without a credential = %d", path, status)
		}
	}
	if status, _ := s.call(http.MethodGet, "/api/modules", "secret", ""); status != http.StatusOK {
		t.Fatalf("reading with the token = %d", status)
	}
	if status, _ := s.call(http.MethodGet, "/healthz", "", ""); status != http.StatusOK {
		t.Fatalf("healthz = %d", status)
	}

	// The password opens a session, and that session reads.
	status, raw := s.call(http.MethodPost, "/api/login", "", `{"password":"pw"}`)
	if status != http.StatusOK {
		t.Fatalf("login = %d %s", status, raw)
	}
	if status, _ := s.call(http.MethodPost, "/api/login", "", `{"password":"nope"}`); status != http.StatusUnauthorized {
		t.Fatalf("a wrong password = %d", status)
	}
	if status, raw := s.session(http.MethodGet, "/api/modules"); status != http.StatusOK {
		t.Fatalf("reading with the session = %d %s", status, raw)
	}
	if status, _ := s.call(http.MethodPut, "/api/modules/Analysis/ai", "", `{"markdown":"x"}`); status != http.StatusUnauthorized {
		t.Fatalf("writing without the token = %d", status)
	}
	if status, _ := s.call(http.MethodPut, "/api/modules/Analysis/ai", "wrong", `{"markdown":"x"}`); status != http.StatusUnauthorized {
		t.Fatalf("writing with a wrong token = %d", status)
	}
	if status, _ := s.call(http.MethodDelete, "/api/modules/Analysis", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("deleting without the token = %d", status)
	}
}

func TestOnlyTwoKinds(t *testing.T) {
	s := testDB(t)
	if status, raw := s.call(http.MethodPut, "/api/modules/Analysis/teacher", "secret",
		`{"markdown":"x"}`); status != http.StatusBadRequest {
		t.Fatalf("a third kind = %d %s", status, raw)
	}
	if err := put(nil, "", KindAI, ""); err == nil {
		t.Fatal("an empty module name must be refused")
	}
}

// Nothing over MCP answers before the unlock, however good the token is: a
// connection somebody added is no access on its own.
func TestEverythingIsLockedUntilTheUnlock(t *testing.T) {
	db, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &testServer{t: t, server: httptest.NewServer(routes(db, "secret", "pw", t.TempDir()))}

	rules := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_rules","arguments":{}}}`
	if response := s.mcp("secret", rules); response["error"] == nil {
		t.Fatalf("get_rules answered while locked: %v", response)
	}

	wrong := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":
		{"name":"unlock","arguments":{"password":"guess"}}}`
	if result := s.mcp("", wrong)["result"].(map[string]any); result["isError"] != true {
		t.Fatalf("a wrong password unlocked: %v", result)
	}
	if response := s.mcp("secret", rules); response["error"] == nil {
		t.Fatal("still locked after a wrong password, but a tool answered")
	}

	right := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":
		{"name":"unlock","arguments":{"password":"pw"}}}`
	if result := s.mcp("", right)["result"].(map[string]any); result["isError"] == true {
		t.Fatalf("unlock failed: %v", result)
	}
	if response := s.mcp("secret", rules); response["error"] != nil {
		t.Fatalf("locked after the unlock: %v", response)
	}

	// An unlock that has run out is no unlock.
	if err := setOpenUntil(db, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if response := s.mcp("secret", rules); response["error"] == nil {
		t.Fatal("an expired unlock still let a tool answer")
	}
}

// Over MCP, reading needs no token and the token adds the one writing tool.
func TestMCPToolsFollowTheToken(t *testing.T) {
	s := testDB(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	names := func(response map[string]any) []string {
		result, ok := response["result"].(map[string]any)
		if !ok {
			s.t.Fatalf("response = %v", response)
		}
		var out []string
		for _, tool := range result["tools"].([]any) {
			out = append(out, tool.(map[string]any)["name"].(string))
		}
		return out
	}

	// Reading: the rules, the listing and the notes. The token adds the two
	// tools that write.
	// unlock stands beside them, which is what the counts below take in.
	if got := names(s.mcp("", list)); len(got) != 4 {
		t.Fatalf("without a token = %v", got)
	}
	if got := names(s.mcp("secret", list)); len(got) != 6 {
		t.Fatalf("with the token = %v", got)
	}

	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"set_notes",
		"arguments":{"module":"Analysis","kind":"ai","markdown":"Reihen üben."}}}`
	result := s.mcp("secret", call)["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("set_notes failed: %v", result)
	}

	read := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_notes",
		"arguments":{"module":"analysis"}}}`
	content := s.mcp("", read)["result"].(map[string]any)["structuredContent"].(map[string]any)
	ai := content["ai"].(map[string]any)
	if ai["markdown"] != "Reihen üben." {
		t.Fatalf("get_notes = %v", content)
	}

	// Without the token the writing tool is not there at all.
	if response := s.mcp("", call); response["error"] == nil {
		t.Fatalf("set_notes without a token = %v", response)
	}
}

func TestNotFoundIsRecognisable(t *testing.T) {
	db, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := get(db, "Nothing", KindMine); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if err := remove(db, "Nothing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

// The spelling a module was first written with stays, however it is asked for.
func TestSpellingStays(t *testing.T) {
	s := testDB(t)
	s.call(http.MethodPut, "/api/modules/Analysis/mine", "secret", `{"markdown":"a"}`)
	s.call(http.MethodPut, "/api/modules/ANALYSIS/ai", "secret", `{"markdown":"b"}`)

	_, raw := s.call(http.MethodGet, "/api/modules", "secret", "")
	var list []Module
	json.Unmarshal(raw, &list)
	if len(list) != 1 || list[0].Module != "Analysis" {
		t.Fatalf("list = %+v", list)
	}
	_, raw = s.call(http.MethodGet, "/api/modules/analysis", "secret", "")
	if !strings.Contains(string(raw), `"module":"Analysis"`) {
		t.Fatalf("body = %s", raw)
	}
}

// The rules are one document for everything, read by anyone, written with the
// token - and the agent is told to read them first.
func TestRules(t *testing.T) {
	s := testDB(t)

	status, raw := s.call(http.MethodGet, "/api/rules", "secret", "")
	if status != http.StatusOK || !strings.Contains(string(raw), `"markdown":""`) {
		t.Fatalf("empty rules = %d %s", status, raw)
	}
	if status, _ = s.call(http.MethodPut, "/api/rules", "", `{"markdown":"x"}`); status != http.StatusUnauthorized {
		t.Fatalf("writing without the token = %d", status)
	}

	body := `{"markdown":"# Regeln\n- Sei direkt.\n- Keine Zusammenfassungen."}`
	if status, raw = s.call(http.MethodPut, "/api/rules", "secret", body); status != http.StatusOK {
		t.Fatalf("write = %d %s", status, raw)
	}
	var out Rules
	json.Unmarshal(raw, &out)
	if !strings.Contains(out.Markdown, "Sei direkt") || out.UpdatedAt == "" {
		t.Fatalf("rules = %+v", out)
	}

	read := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"get_rules","arguments":{}}}`
	content := s.mcp("", read)["result"].(map[string]any)["structuredContent"].(map[string]any)
	if !strings.Contains(content["markdown"].(string), "Keine Zusammenfassungen") {
		t.Fatalf("get_rules = %v", content)
	}

	// Writing them over MCP needs the token, like every other change.
	write := `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"set_rules",
		"arguments":{"markdown":"# Regeln\n- Kurz halten."}}}`
	if response := s.mcp("", write); response["error"] == nil {
		t.Fatalf("set_rules without the token = %v", response)
	}
	if result := s.mcp("secret", write)["result"].(map[string]any); result["isError"] == true {
		t.Fatalf("set_rules = %v", result)
	}
	_, raw = s.call(http.MethodGet, "/api/rules", "secret", "")
	if !strings.Contains(string(raw), "Kurz halten") {
		t.Fatalf("rules after the write = %s", raw)
	}
}

// The page is served when it lies in the frontend directory, and the API keeps
// working next to it.
func TestFrontendIsServedWhenPresent(t *testing.T) {
	db, err := open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>tracker</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(routes(db, "secret", "pw", dir))
	defer server.Close()

	response, err := server.Client().Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(raw), "tracker") {
		t.Fatalf("page = %s", raw)
	}

	// Without a page, / answers with what this service is.
	plain := httptest.NewServer(routes(db, "secret", "pw", t.TempDir()))
	defer plain.Close()
	response, err = plain.Client().Get(plain.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ = io.ReadAll(response.Body)
	if !strings.Contains(string(raw), `"service":"noodle_tracker"`) {
		t.Fatalf("fallback = %s", raw)
	}
}
