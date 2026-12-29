package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/usamagulzar/liberationdpi/internal/engine"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/settings"
)

func newTestServer(t *testing.T) (*Server, http.Handler) {
	p, err := paths.At(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(p, st, "test", engine.NewLog(p.Log))
	t.Cleanup(e.Close) // runs before TempDir is removed
	s := &Server{E: e, token: "tok", host: "127.0.0.1:1"}
	return s, s.routes()
}

func do(h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:1"
	for k, v := range hdr {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestAuthAndGuards(t *testing.T) {
	_, h := newTestServer(t)
	cookie := map[string]string{"Cookie": cookieName + "=tok"}

	if w := do(h, "GET", "/api/state", "", nil); w.Code != 401 {
		t.Errorf("no cookie: %d", w.Code)
	}
	if w := do(h, "GET", "/api/state", "", map[string]string{"Cookie": cookieName + "=nope"}); w.Code != 401 {
		t.Errorf("wrong cookie: %d", w.Code)
	}
	if w := do(h, "GET", "/api/state", "", cookie); w.Code != 200 {
		t.Errorf("good cookie: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/api/state", "", map[string]string{"Cookie": cookieName + "=tok", "Host": "evil.test"}); w.Code != 403 {
		t.Errorf("foreign host: %d", w.Code)
	}
	if w := do(h, "POST", "/api/settings", `{"mode":"off"}`, map[string]string{"Cookie": cookieName + "=tok", "X-LDPI": "1", "Origin": "http://evil.test"}); w.Code != 403 {
		t.Errorf("foreign origin: %d", w.Code)
	}
	if w := do(h, "POST", "/api/settings", `{"mode":"off"}`, cookie); w.Code != 403 {
		t.Errorf("missing CSRF header: %d", w.Code)
	}
	// Token login sets the cookie and redirects.
	w := do(h, "GET", "/?t=tok", "", nil)
	if w.Code != 302 || !strings.Contains(w.Header().Get("Set-Cookie"), "HttpOnly") {
		t.Errorf("login: %d %v", w.Code, w.Header())
	}
	if w := do(h, "GET", "/", "", cookie); w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Errorf("index: %d", w.Code)
	}
}

func TestSiteValidation(t *testing.T) {
	s, h := newTestServer(t)
	hdr := map[string]string{"Cookie": cookieName + "=tok", "X-LDPI": "1"}
	if w := do(h, "POST", "/api/sites", `{"action":"add","domain":"x.com,DIRECT"}`, hdr); w.Code != 400 {
		t.Errorf("injection accepted: %d", w.Code)
	}
	if w := do(h, "POST", "/api/sites", `{"action":"add","domain":"https://Bsky.App/x","method":"desync"}`, hdr); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	got := s.E.Store.Get().Sites
	if len(got) != 1 || got[0].Domain != "bsky.app" || got[0].Method != settings.MethodDesync {
		t.Errorf("sites = %+v", got)
	}
	if w := do(h, "POST", "/api/settings", `{"mixedPort":80}`, hdr); w.Code != 400 {
		t.Errorf("privileged port accepted: %d", w.Code)
	}
}
