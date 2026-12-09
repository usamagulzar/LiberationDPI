package engine

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/usamagulzar/liberationdpi/internal/settings"
)

const maxExtHosts = 30

// cleanHosts turns page-reported hostnames into unique rule domains.
func cleanHosts(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range in {
		d, err := settings.NormalizeDomain(h)
		if err != nil {
			continue
		}
		d = settings.RuleDomain(d)
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
		if len(out) == maxExtHosts {
			break
		}
	}
	return out
}

// TestHosts probes hosts a browser page failed to load, the same way a scan
// does (direct, then desync, then tunnel). With add set it records the
// blocked ones under parent (the page's site) and applies them.
func (e *Engine) TestHosts(ctx context.Context, hosts []string, add bool, parent string) ([]RelatedResult, error) {
	hs := cleanHosts(hosts)
	if len(hs) == 0 {
		return nil, errors.New("no valid hosts")
	}
	if parent != "" {
		if p, err := settings.NormalizeDomain(parent); err == nil {
			parent = settings.RuleDomain(p)
		} else {
			parent = ""
		}
	}
	e.op.Lock()
	defer e.op.Unlock()
	defer e.restoreDesync()
	e.desync.Stop()
	verdict := e.classifyLocked(ctx, hs, e.Store.Get().DesyncStrategy)
	var out []RelatedResult
	var toAdd []settings.Site
	for _, h := range hs {
		r := RelatedResult{Host: h, Domain: h, Verdict: verdict[h]}
		if r.Verdict == "" {
			r.Verdict = "unreachable"
		}
		if add && (r.Verdict == "desync" || r.Verdict == "tunnel") {
			p := parent
			if p == h {
				p = ""
			}
			toAdd = append(toAdd, settings.Site{Domain: h, Method: r.Verdict, Parent: p, Status: r.Verdict})
			r.Added = true
		}
		out = append(out, r)
	}
	if len(toAdd) > 0 {
		_, err := e.Store.Update(func(st *settings.Settings) error {
			for _, a := range toAdd {
				st.Sites = dropSite(st.Sites, a.Domain)
				st.Removed = without(st.Removed, a.Domain)
				st.Sites = append(st.Sites, a)
			}
			return nil
		})
		if err != nil {
			for i := range out {
				out[i].Added = false
			}
		} else {
			e.ApplySoon()
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Verdict < out[j].Verdict })
	e.Log.Printf("extension test: %d hosts, %d added", len(out), countAdded(out))
	return out, nil
}

// AddHosts routes hosts with a method the user chose by hand, no testing.
func (e *Engine) AddHosts(hosts []string, method, parent string) (int, error) {
	hs := cleanHosts(hosts)
	if len(hs) == 0 {
		return 0, errors.New("no valid hosts")
	}
	if method != settings.MethodDesync {
		method = settings.MethodTunnel
	}
	if p, err := settings.NormalizeDomain(parent); err == nil {
		parent = settings.RuleDomain(p)
	} else {
		parent = ""
	}
	_, err := e.Store.Update(func(st *settings.Settings) error {
		for _, h := range hs {
			p := parent
			if p == h {
				p = ""
			}
			st.Sites = dropSite(st.Sites, h)
			st.Removed = without(st.Removed, h)
			st.Sites = append(st.Sites, settings.Site{Domain: h, Method: method, Parent: p})
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	e.ApplySoon()
	return len(hs), nil
}

func dropSite(in []settings.Site, d string) []settings.Site {
	out := in[:0:0]
	for _, x := range in {
		if !strings.EqualFold(x.Domain, d) {
			out = append(out, x)
		}
	}
	return out
}

// RoutedBy says how a host is handled now: "" when no site rule covers it.
func (e *Engine) RoutedBy(host string) (method string, ok bool) {
	for _, s := range settings.Active(e.Sites()) {
		if host == s.Domain || strings.HasSuffix(host, "."+s.Domain) {
			return s.Method, true
		}
	}
	return "", false
}
