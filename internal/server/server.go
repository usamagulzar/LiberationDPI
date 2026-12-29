// Package server is the local web backend for the app window. It listens on
// 127.0.0.1 only, on a random port, and requires a per-launch token.
package server

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/catalog"
	"github.com/usamagulzar/liberationdpi/internal/desync"
	"github.com/usamagulzar/liberationdpi/internal/engine"
	"github.com/usamagulzar/liberationdpi/internal/settings"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
)

//go:embed web
var webFS embed.FS

// Hooks are app-level actions the UI can trigger.
type Hooks struct {
	Quit      func()
	Uninstall func() error
	Restart   func() // after self-update
}

// Server serves the UI and JSON API.
type Server struct {
	E     *engine.Engine
	H     Hooks
	token string
	host  string
	URL   string
	ext   *extAPI
}

const cookieName = "ldpi"

// Start listens and serves in the background.
func Start(e *engine.Engine, h Hooks) (*Server, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	s := &Server{E: e, H: h, token: hex.EncodeToString(b), host: l.Addr().String()}
	s.URL = fmt.Sprintf("http://%s/?t=%s", s.host, s.token)
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)
	s.startExt()
	return s, nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(static))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			if t := r.URL.Query().Get("t"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
				http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusFound) // drop the token from the address bar
				return
			}
		}
		if !s.authed(r) {
			http.Error(w, "Open LiberationDPI from its tray icon.", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	})
	api := func(path string, fn func(*http.Request) (any, error)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !s.authed(r) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.Method != http.MethodGet && r.Header.Get("X-LDPI") != "1" {
				http.Error(w, "missing header", http.StatusForbidden) // CSRF guard
				return
			}
			out, err := fn(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			if out == nil {
				out = map[string]bool{"ok": true}
			}
			json.NewEncoder(w).Encode(out)
		})
	}

	api("/api/state", s.state)
	api("/api/logs", func(*http.Request) (any, error) { return s.E.Log.Lines(), nil })
	api("/api/settings", s.updateSettings)
	api("/api/sites", s.sites)
	api("/api/providers", s.providers)
	api("/api/ext", func(*http.Request) (any, error) { return s.extInfo() })
	api("/api/ext/reset", func(*http.Request) (any, error) { return s.extReset() })
	api("/api/ext/install", func(*http.Request) (any, error) {
		out, err := s.extInstall()
		if err == nil {
			if m, ok := out.(map[string]string); ok {
				_ = sysx.OpenFolder(m["folder"])
			}
		}
		return out, err
	})
	api("/api/diagnose", func(r *http.Request) (any, error) {
		var in struct {
			Domain string `json:"domain"`
			Add    bool   `json:"add"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return s.E.Diagnose(r.Context(), in.Domain, in.Add)
	})
	api("/api/related", func(r *http.Request) (any, error) {
		var in struct {
			Domain string `json:"domain"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		res, err := s.E.Related(r.Context(), in.Domain, true)
		return map[string]any{"results": res}, err
	})
	api("/api/catalog", func(*http.Request) (any, error) {
		return map[string]any{"categories": catalog.All(), "have": s.E.Sites()}, nil
	})
	api("/api/catalog/scan", func(r *http.Request) (any, error) {
		var in struct {
			Domains []string `json:"domains"`
			Add     bool     `json:"add"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return nil, s.E.StartScan(in.Domains, in.Add)
	})
	api("/api/sites/scan", func(r *http.Request) (any, error) {
		var in struct {
			Domains []string `json:"domains"`
			All     bool     `json:"all"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return nil, s.E.StartRetest(in.Domains, in.All)
	})
	api("/api/catalog/status", func(*http.Request) (any, error) { return s.E.ScanStatus(), nil })
	api("/api/catalog/cancel", func(*http.Request) (any, error) { s.E.CancelScan(); return nil, nil })
	api("/api/autotune", func(r *http.Request) (any, error) {
		var in struct {
			Extra []string `json:"extra"`
		}
		_ = decode(r, &in)
		res, best, err := s.E.AutoTune(r.Context(), in.Extra)
		return map[string]any{"results": res, "best": best}, err
	})
	api("/api/exits", func(r *http.Request) (any, error) {
		now, opts, err := s.E.Exits(r.Context())
		return map[string]any{"now": now, "options": opts}, err
	})
	api("/api/exit/select", func(r *http.Request) (any, error) {
		var in struct {
			Name string `json:"name"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		return nil, s.E.SelectExit(r.Context(), in.Name)
	})
	api("/api/exit/test", func(r *http.Request) (any, error) { return nil, s.E.TestDelays(r.Context()) })
	api("/api/exit/fastest", func(r *http.Request) (any, error) {
		res, best, err := s.E.FindFastest(r.Context())
		return map[string]any{"results": res, "best": best}, err
	})
	api("/api/speed", func(r *http.Request) (any, error) {
		mbps, err := s.E.SpeedTest(r.Context())
		return map[string]float64{"mbps": mbps}, err
	})
	api("/api/sources/test", func(r *http.Request) (any, error) { return s.E.TestSources(r.Context()), nil })
	api("/api/warp/register", func(r *http.Request) (any, error) { return nil, s.E.RegisterWarp(r.Context()) })
	api("/api/nodes", s.nodes)
	api("/api/trust", func(r *http.Request) (any, error) {
		var in engine.Pending
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		st := s.E.Status()
		if st.Pending == nil || st.Pending.Name != in.Name || st.Pending.SHA256 != in.SHA256 {
			return nil, errors.New("nothing is waiting for that confirmation")
		}
		return nil, s.E.TrustAsset(r.Context(), in.Name, in.SHA256)
	})
	api("/api/retry", func(r *http.Request) (any, error) { return nil, s.E.Retry(r.Context()) })
	api("/api/update/check", func(r *http.Request) (any, error) { return s.E.CheckUpdate(r.Context(), false) })
	api("/api/update/apply", func(r *http.Request) (any, error) {
		if err := s.E.ApplyUpdate(r.Context()); err != nil {
			return nil, err
		}
		go func() { time.Sleep(500 * time.Millisecond); s.H.Restart() }()
		return nil, nil
	})
	api("/api/engine/update", func(r *http.Request) (any, error) {
		v, err := s.E.UpdateEngine(r.Context())
		return map[string]string{"version": v}, err
	})
	api("/api/legacy/cleanup", func(r *http.Request) (any, error) {
		err := sysx.CleanupLegacy()
		_ = s.E.Apply(r.Context())
		return nil, err
	})
	api("/api/folder", func(*http.Request) (any, error) { return nil, sysx.OpenFolder(s.E.P.Data) })
	api("/api/quit", func(*http.Request) (any, error) {
		go func() { time.Sleep(300 * time.Millisecond); s.H.Quit() }()
		return nil, nil
	})
	api("/api/uninstall", func(*http.Request) (any, error) {
		go func() { time.Sleep(300 * time.Millisecond); _ = s.H.Uninstall() }()
		return nil, nil
	})
	return s.guard(mux)
}

// guard rejects requests whose Host is not our loopback address (blocks DNS
// rebinding) and cross-origin requests.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.host {
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+s.host {
			http.Error(w, "bad origin", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1
}

func decode(r *http.Request, v any) error {
	if r.Method != http.MethodPost {
		return errors.New("POST required")
	}
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

type siteView struct {
	Domain string `json:"domain"`
	Method string `json:"method"`
	Shared bool   `json:"shared"`
	Parent string `json:"parent,omitempty"`
	Status string `json:"status,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

func (s *Server) state(r *http.Request) (any, error) {
	set := s.E.Store.Get()
	set.Trusted = nil
	remote := s.E.RemoteDomains()
	var sites []siteView
	for _, st := range s.E.Sites() {
		sites = append(sites, siteView{st.Domain, st.Method, remote[st.Domain], st.Parent, st.Status, st.Hidden})
	}
	return map[string]any{
		"version":    s.E.Version,
		"settings":   set,
		"status":     s.E.Status(),
		"sites":      sites,
		"strategies": desync.Strategies,
		"update":     s.E.UpdateInfo(),
		"platform":   map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "full": sysx.Supported},
	}, nil
}

type settingsPatch struct {
	Mode           *string `json:"mode"`
	TUN            *bool   `json:"tun"`
	Desync         *bool   `json:"desync"`
	DesyncStrategy *string `json:"desyncStrategy"`
	WARP           *bool   `json:"warp"`
	PublicNodes    *bool   `json:"publicNodes"`
	BlockAds       *bool   `json:"blockAds"`
	RemoteLists    *bool   `json:"remoteLists"`
	MixedPort      *int    `json:"mixedPort"`
	ExcludeRegions *string `json:"excludeRegions"`
	Autostart      *bool   `json:"autostart"`
	CheckUpdates   *bool   `json:"checkUpdates"`
	NotifyFallback *bool   `json:"notifyFallback"`
}

func (s *Server) updateSettings(r *http.Request) (any, error) {
	var p settingsPatch
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if p.Autostart != nil {
		exe, _ := os.Executable()
		if err := sysx.SetAutostart(*p.Autostart, exe); err != nil {
			return nil, err
		}
	}
	reapply := false
	_, err := s.E.Store.Update(func(st *settings.Settings) error {
		if p.Mode != nil {
			switch *p.Mode {
			case settings.ModeSmart, settings.ModeGlobal, settings.ModeOff:
				st.Mode, reapply = *p.Mode, true
			default:
				return errors.New("unknown mode")
			}
		}
		if p.ExcludeRegions != nil {
			if err := settings.ValidateRegex(*p.ExcludeRegions); err != nil {
				return fmt.Errorf("region filter: %v", err)
			}
			st.ExcludeRegions, reapply = *p.ExcludeRegions, true
		}
		if p.MixedPort != nil {
			if *p.MixedPort < 1024 || *p.MixedPort > 65535 {
				return errors.New("port must be 1024-65535")
			}
			st.MixedPort, reapply = *p.MixedPort, true
		}
		if p.DesyncStrategy != nil {
			st.DesyncStrategy = desync.Find(*p.DesyncStrategy).ID
			reapply = true
		}
		setb := func(dst *bool, v *bool, re bool) {
			if v != nil {
				*dst = *v
				reapply = reapply || re
			}
		}
		setb(&st.TUN, p.TUN, true)
		setb(&st.Desync, p.Desync, true)
		setb(&st.WARP, p.WARP, true)
		setb(&st.PublicNodes, p.PublicNodes, true)
		setb(&st.BlockAds, p.BlockAds, true)
		setb(&st.RemoteLists, p.RemoteLists, true)
		setb(&st.Autostart, p.Autostart, false)
		setb(&st.CheckUpdates, p.CheckUpdates, false)
		setb(&st.NotifyFallback, p.NotifyFallback, false)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if reapply {
		s.E.ApplySoon()
	}
	return nil, nil
}

func (s *Server) sites(r *http.Request) (any, error) {
	var in struct {
		Action  string   `json:"action"` // add | remove | method | hide | show | hide_open | show_all
		Domain  string   `json:"domain"`
		Domains []string `json:"domains"`
		Method  string   `json:"method"`
		Cascade bool     `json:"cascade"` // remove: also remove the children
		Status  string   `json:"status"`  // remove_status: open | unreachable | desync | tunnel
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	remote := s.E.RemoteDomains()
	current := map[string]settings.Site{}
	for _, x := range s.E.Sites() {
		current[x.Domain] = x
	}
	var d string
	switch in.Action {
	case "hide_open", "show_all", "remove_many", "remove_all", "remove_status":
	default:
		var err error
		if d, err = settings.NormalizeDomain(in.Domain); err != nil {
			return nil, err
		}
	}
	m := settings.MethodTunnel
	switch in.Method {
	case settings.MethodDesync, settings.MethodOff:
		m = in.Method
	}
	// setHidden writes a local override for a site, keeping everything else.
	setHidden := func(st *settings.Settings, dom string, hidden bool) {
		cur, ok := current[dom]
		if !ok {
			return
		}
		cur.Hidden = hidden
		var keep []settings.Site
		for _, x := range st.Sites {
			if x.Domain != dom {
				keep = append(keep, x)
			}
		}
		st.Sites = append(keep, cur)
	}
	_, err := s.E.Store.Update(func(st *settings.Settings) error {
		switch in.Action {
		case "hide", "show":
			setHidden(st, d, in.Action == "hide")
			return nil
		case "remove", "remove_many", "remove_all", "remove_status":
			if in.Action == "remove" || in.Action == "remove_many" {
				if in.Action == "remove" {
					in.Domains = []string{d}
				}
			}
			del := map[string]bool{}
			for _, raw := range in.Domains {
				if dd, err := settings.NormalizeDomain(raw); err == nil {
					del[dd] = true
				}
			}
			for dom, x := range current {
				if in.Action == "remove_all" || (in.Action == "remove_status" && statusOf(x) == in.Status) {
					del[dom] = true
				}
			}
			if in.Cascade || in.Action == "remove_all" {
				for dom, x := range current {
					if x.Parent != "" && del[x.Parent] {
						del[dom] = true
					}
				}
			}
			var keep []settings.Site
			for _, x := range st.Sites {
				if !del[x.Domain] {
					keep = append(keep, x)
				}
			}
			st.Sites = keep
			for dom := range del {
				if remote[dom] {
					st.Removed = append(st.Removed, dom)
				}
			}
			// children that stay become main sites on their own
			for dom, x := range current {
				if del[dom] || x.Parent == "" || !del[x.Parent] {
					continue
				}
				x.Parent = ""
				var k2 []settings.Site
				for _, y := range st.Sites {
					if y.Domain != dom {
						k2 = append(k2, y)
					}
				}
				st.Sites = append(k2, x)
			}
			return nil
		case "hide_open":
			for dom, x := range current {
				if x.Status == "open" {
					setHidden(st, dom, true)
				}
			}
			return nil
		case "show_all":
			for dom, x := range current {
				if x.Hidden {
					setHidden(st, dom, false)
				}
			}
			return nil
		}
		var keep []settings.Site
		for _, x := range st.Sites {
			if x.Domain != d {
				keep = append(keep, x)
			}
		}
		st.Sites = keep
		switch in.Action {
		case "add", "method":
			ns := settings.Site{Domain: d, Method: m}
			if in.Action == "method" { // keep where it sits in the tree
				old := current[d]
				ns.Parent, ns.Hidden = old.Parent, old.Hidden
				ns.Status = old.Status
				if ns.Status == "open" && m != settings.MethodOff {
					ns.Status = ""
				}
			}
			st.Sites = append(st.Sites, ns)
			var rm []string
			for _, x := range st.Removed {
				if x != d {
					rm = append(rm, x)
				}
			}
			st.Removed = rm
		default:
			return errors.New("unknown action")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch in.Action {
	case "hide", "show", "hide_open", "show_all":
		return nil, nil // view-only change: no need to rebuild the engine
	}
	s.E.ApplySoon()
	return nil, nil
}

func (s *Server) providers(r *http.Request) (any, error) {
	var in struct {
		Action string `json:"action"` // add | remove | toggle
		Name   string `json:"name"`
		URL    string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	_, err := s.E.Store.Update(func(st *settings.Settings) error {
		switch in.Action {
		case "add":
			p, err := settings.ValidateProvider(settings.Provider{Name: in.Name, URL: in.URL, Enabled: true, Desc: "Added by you."})
			if err != nil {
				return err
			}
			for _, x := range st.Providers {
				if settings.ProviderKey(x.Name) == settings.ProviderKey(p.Name) {
					return errors.New("a source with that name already exists")
				}
			}
			st.Providers = append(st.Providers, p)
		case "remove", "toggle":
			found := false
			var out []settings.Provider
			for _, x := range st.Providers {
				if x.Name == in.Name {
					found = true
					if in.Action == "remove" {
						continue
					}
					x.Enabled = !x.Enabled
				}
				out = append(out, x)
			}
			if !found {
				return errors.New("no such source")
			}
			st.Providers = out
		default:
			return errors.New("unknown action")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.E.ApplySoon()
	return nil, nil
}

// statusOf is a site's scan status, with unscanned sites counting as "".
func statusOf(x settings.Site) string { return x.Status }

// nodes lists, adds and removes the user's own servers. Keys never leave the
// app again: the list carries only name, type and address.
func (s *Server) nodes(r *http.Request) (any, error) {
	if r.Method == http.MethodPost {
		var in struct {
			Action string `json:"action"` // add | remove
			Text   string `json:"text"`
			Name   string `json:"name"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		switch in.Action {
		case "add":
			n, bad, err := s.E.Nodes.Add(in.Text)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				s.E.ApplySoon()
			}
			return map[string]any{"added": n, "errors": bad}, nil
		case "remove":
			if err := s.E.Nodes.Remove(in.Name); err != nil {
				return nil, err
			}
			s.E.ApplySoon()
			return nil, nil
		}
		return nil, errors.New("unknown action")
	}
	type view struct {
		Name   string `json:"name"`
		Type   string `json:"type"`
		Server string `json:"server"`
		Port   int    `json:"port"`
	}
	out := []view{}
	for _, n := range s.E.Nodes.List() {
		out = append(out, view{n.Name, n.Type, n.Server, n.Port})
	}
	return out, nil
}
