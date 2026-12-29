package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/extension"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/settings"
)

// The extension finds the app by trying this port range on 127.0.0.1.
const (
	ExtPortFirst = 47831
	ExtPortLast  = 47840
)

// extAPI is the second listener, used only by the browser extension. It never
// serves the app UI. Every call needs the pairing key (shown in the app) and
// an extension Origin, so a web page cannot drive it.
type extAPI struct {
	s    *Server
	mu   sync.Mutex
	key  string
	port int
	seen time.Time
}

func (x *extAPI) keyFile() string { return filepath.Join(x.s.E.P.Data, "extension.key") }

func (x *extAPI) loadKey() error {
	if b, err := os.ReadFile(x.keyFile()); err == nil && len(strings.TrimSpace(string(b))) == 32 {
		x.key = strings.TrimSpace(string(b))
		return nil
	}
	return x.newKey()
}

func (x *extAPI) newKey() error {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	k := hex.EncodeToString(b)
	if err := paths.WriteFileAtomic(x.keyFile(), []byte(k), 0o600); err != nil {
		return err
	}
	x.key = k
	return nil
}

// startExt listens on the first free port of the range. A failure only
// disables the extension; the app itself keeps working.
func (s *Server) startExt() {
	x := &extAPI{s: s}
	if err := x.loadKey(); err != nil {
		s.E.Log.Printf("extension api: %v", err)
		return
	}
	var l net.Listener
	for p := ExtPortFirst; p <= ExtPortLast; p++ {
		if ll, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			l, x.port = ll, p
			break
		}
	}
	if l == nil {
		s.E.Log.Printf("extension api: no free port in %d-%d", ExtPortFirst, ExtPortLast)
		return
	}
	s.ext = x
	srv := &http.Server{Handler: x.routes(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)
}

func okOrigin(o string) bool {
	return strings.HasPrefix(o, "chrome-extension://") || strings.HasPrefix(o, "moz-extension://")
}

func (x *extAPI) routes() http.Handler {
	mux := http.NewServeMux()
	handle := func(path string, authed bool, fn func(*http.Request) (any, error)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			h, _, _ := net.SplitHostPort(r.Host)
			// Browsers omit Origin on simple extension GETs, so a missing one is
			// fine; a web page always sends its own, and is refused. Pages
			// also cannot send the key without a CORS preflight we never allow.
			if (h != "127.0.0.1" && h != "localhost") || (origin != "" && !okOrigin(origin)) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if authed {
				x.mu.Lock()
				want := x.key
				x.mu.Unlock()
				got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
				if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
					http.Error(w, "bad key", http.StatusUnauthorized)
					return
				}
				x.mu.Lock()
				x.seen = time.Now()
				x.mu.Unlock()
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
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
	handle("/ext/ping", false, func(*http.Request) (any, error) {
		return map[string]any{"app": "liberationdpi", "port": x.port}, nil
	})
	handle("/ext/status", true, x.status)
	handle("/ext/mode", true, func(r *http.Request) (any, error) {
		var in struct {
			Mode string `json:"mode"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		switch in.Mode {
		case settings.ModeSmart, settings.ModeGlobal, settings.ModeOff:
		default:
			return nil, errors.New("unknown mode")
		}
		if _, err := x.s.E.Store.Update(func(st *settings.Settings) error { st.Mode = in.Mode; return nil }); err != nil {
			return nil, err
		}
		x.s.E.ApplySoon()
		return nil, nil
	})
	handle("/ext/test", true, func(r *http.Request) (any, error) {
		var in struct {
			Hosts  []string `json:"hosts"`
			Add    bool     `json:"add"`
			Parent string   `json:"parent"`
			Auto   bool     `json:"auto"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		// Finish even if the popup closes: a cancelled probe would look blocked.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
		defer cancel()
		res, err := x.s.E.TestHosts(ctx, in.Hosts, in.Add, in.Parent, in.Auto)
		return map[string]any{"results": res}, err
	})
	handle("/ext/add", true, func(r *http.Request) (any, error) {
		var in struct {
			Hosts  []string `json:"hosts"`
			Method string   `json:"method"`
			Parent string   `json:"parent"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		n, err := x.s.E.AddHosts(in.Hosts, in.Method, in.Parent)
		return map[string]any{"added": n}, err
	})
	return mux
}

func (x *extAPI) status(r *http.Request) (any, error) {
	st := x.s.E.Status()
	set := x.s.E.Store.Get()
	type routedBy struct {
		Domain string `json:"domain"`
		Method string `json:"method"`
		Auto   bool   `json:"auto,omitempty"` // only an automatic Off parent covers it
	}
	routed := map[string]routedBy{}
	for _, h := range strings.Split(r.URL.Query().Get("hosts"), ",") {
		if d, err := settings.NormalizeDomain(h); err == nil {
			if dom, m, ok := x.s.E.RoutedBy(d); ok {
				routed[d] = routedBy{dom, m, x.s.E.AutoOff(d)}
			}
		}
	}
	type siteOut struct {
		Domain string `json:"domain"`
		Method string `json:"method"`
		Parent string `json:"parent,omitempty"`
	}
	var sites []siteOut
	var pageRule string
	if p, err := settings.NormalizeDomain(r.URL.Query().Get("page")); err == nil {
		pageRule = settings.RuleDomain(p)
		for _, s := range x.s.E.PageSites(pageRule) {
			sites = append(sites, siteOut{s.Domain, s.Effective(), s.Parent})
		}
	}
	return map[string]any{
		"mode":      set.Mode,
		"phase":     st.Phase,
		"message":   st.Message,
		"exit":      st.Exit,
		"exitDelay": st.ExitDelay,
		"version":   x.s.E.Version,
		"routed":    routed,
		"page":      pageRule,
		"sites":     sites,
	}, nil
}

// extInfo backs the "Browser extension" card in the app.
func (s *Server) extInfo() (any, error) {
	if s.ext == nil {
		return nil, errors.New("the extension port is unavailable (ports 47831-47840 are all in use)")
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	seen := ""
	if !s.ext.seen.IsZero() {
		seen = s.ext.seen.Format(time.RFC3339)
	}
	return map[string]any{
		"key":    s.ext.key,
		"port":   s.ext.port,
		"seen":   seen,
		"folder": filepath.Join(s.E.P.Data, "extension"),
	}, nil
}

func (s *Server) extReset() (any, error) {
	if s.ext == nil {
		return nil, errors.New("the extension port is unavailable")
	}
	s.ext.mu.Lock()
	err := s.ext.newKey()
	s.ext.seen = time.Time{}
	s.ext.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.extInfo()
}

func (s *Server) extInstall() (any, error) {
	dir := filepath.Join(s.E.P.Data, "extension")
	if err := extension.Extract(dir); err != nil {
		return nil, err
	}
	if err := extension.ExtractFirefox(filepath.Join(s.E.P.Data, "extension-firefox")); err != nil {
		return nil, err
	}
	return map[string]string{"folder": dir}, nil
}
