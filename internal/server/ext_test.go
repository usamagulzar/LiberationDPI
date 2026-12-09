package server

import (
	"net/http"
	"testing"

	"github.com/usamagulzar/liberationdpi/internal/settings"
)

func seedTree(t *testing.T, s *Server) {
	_, err := s.E.Store.Update(func(st *settings.Settings) error {
		st.RemoteLists = false
		st.Sites = []settings.Site{
			{Domain: "a.com", Method: "tunnel"},
			{Domain: "cdn.a.com", Method: "tunnel", Parent: "a.com", Status: "tunnel"},
			{Domain: "img.a.com", Method: "tunnel", Parent: "a.com", Status: "open"},
			{Domain: "b.com", Method: "tunnel"},
			{Domain: "dead.b.com", Method: "tunnel", Parent: "b.com", Status: "unreachable"},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func domains(s *Server) map[string]string {
	m := map[string]string{}
	for _, x := range s.E.Store.Get().Sites {
		m[x.Domain] = x.Parent
	}
	return m
}

func TestRemoveCascadeAndBulk(t *testing.T) {
	s, h := newTestServer(t)
	hdr := map[string]string{"Cookie": cookieName + "=tok", "X-LDPI": "1"}
	seedTree(t, s)

	// Only the parent: children stay as main sites.
	if w := do(h, "POST", "/api/sites", `{"action":"remove_many","domains":["a.com"]}`, hdr); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	m := domains(s)
	if _, ok := m["a.com"]; ok || m["cdn.a.com"] != "" || m["img.a.com"] != "" {
		t.Errorf("after parent-only: %v", m)
	}

	// Parent with children.
	if w := do(h, "POST", "/api/sites", `{"action":"remove","domain":"b.com","cascade":true}`, hdr); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	m = domains(s)
	if _, ok := m["b.com"]; ok {
		t.Errorf("b.com kept: %v", m)
	}
	if _, ok := m["dead.b.com"]; ok {
		t.Errorf("child kept after cascade: %v", m)
	}

	// By status, then everything.
	if w := do(h, "POST", "/api/sites", `{"action":"remove_status","status":"open"}`, hdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if _, ok := domains(s)["img.a.com"]; ok {
		t.Error("open site kept")
	}
	if w := do(h, "POST", "/api/sites", `{"action":"remove_all"}`, hdr); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if n := len(s.E.Store.Get().Sites); n != 0 {
		t.Errorf("%d sites left", n)
	}
}

func TestExtensionAuth(t *testing.T) {
	s, _ := newTestServer(t)
	x := &extAPI{s: s}
	if err := x.loadKey(); err != nil {
		t.Fatal(err)
	}
	h := x.routes()
	good := map[string]string{"Origin": "chrome-extension://abc", "Authorization": "Bearer " + x.key}

	if w := do(h, "GET", "/ext/status", "", good); w.Code != http.StatusOK {
		t.Errorf("paired extension: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/ext/ping", "", map[string]string{"Origin": "chrome-extension://abc"}); w.Code != 200 {
		t.Errorf("ping: %d", w.Code)
	}
	// A web page (even with the key) is refused: wrong Origin.
	if w := do(h, "GET", "/ext/status", "", map[string]string{"Origin": "https://evil.test", "Authorization": "Bearer " + x.key}); w.Code != 403 {
		t.Errorf("web origin: %d", w.Code)
	}
	if w := do(h, "GET", "/ext/status", "", map[string]string{"Authorization": "Bearer " + x.key}); w.Code != 200 {
		t.Errorf("no origin (extension GET): %d", w.Code)
	}
	if w := do(h, "GET", "/ext/status", "", nil); w.Code != 401 {
		t.Errorf("no key: %d", w.Code)
	}
	if w := do(h, "GET", "/ext/status", "", map[string]string{"Origin": "chrome-extension://abc", "Authorization": "Bearer wrong"}); w.Code != 401 {
		t.Errorf("bad key: %d", w.Code)
	}
	bad := map[string]string{"Origin": "chrome-extension://abc", "Authorization": "Bearer " + x.key, "Host": "evil.test:80"}
	if w := do(h, "GET", "/ext/status", "", bad); w.Code != 403 {
		t.Errorf("foreign host: %d", w.Code)
	}
	if w := do(h, "POST", "/ext/mode", `{"mode":"off"}`, good); w.Code != 200 || s.E.Store.Get().Mode != "off" {
		t.Errorf("mode: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/ext/mode", `{"mode":"x"}`, good); w.Code != 400 {
		t.Errorf("bad mode: %d", w.Code)
	}
	if w := do(h, "POST", "/ext/add", `{"hosts":["cdn.example.org","bad host!"],"method":"desync","parent":"example.org"}`, good); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	got := s.E.Store.Get().Sites
	if len(got) != 1 || got[0].Domain != "example.org" && got[0].Parent != "example.org" {
		t.Errorf("sites = %+v", got)
	}
	if w := do(h, "POST", "/ext/add", `{"hosts":["x"]}`, good); w.Code != 400 {
		t.Errorf("no valid hosts: %d", w.Code)
	}
}

func TestExtensionFilesLinkUnderPage(t *testing.T) {
	s, _ := newTestServer(t)
	_, _ = s.E.Store.Update(func(st *settings.Settings) error { st.RemoteLists = false; return nil })
	if _, err := s.E.AddHosts([]string{"cdn.other.net"}, "desync", "page.example.org"); err != nil {
		t.Fatal(err)
	}
	m := map[string]settings.Site{}
	for _, x := range s.E.Store.Get().Sites {
		m[x.Domain] = x
	}
	if p := m["example.org"]; p.Method != settings.MethodOff || p.Status != "open" {
		t.Errorf("page should be added as Off: %+v", p)
	}
	if c := m["other.net"]; c.Parent != "example.org" {
		t.Errorf("link not filed under the page: %+v", m)
	}
	if got := s.E.PageSites("example.org"); len(got) != 2 {
		t.Errorf("PageSites = %+v", got)
	}
	if act := settings.Active(s.E.Sites()); len(act) != 1 || act[0].Domain != "other.net" {
		t.Errorf("Active = %+v", act)
	}
	if len(settings.OffSites(s.E.Sites())) != 1 {
		t.Error("OffSites")
	}
}
