package engine

import (
	"context"
	"errors"
	"slices"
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
func (e *Engine) TestHosts(ctx context.Context, hosts []string, add bool, parent string, auto bool) ([]RelatedResult, error) {
	hs := cleanHosts(hosts)
	if auto { // automatic tests never touch what the user already set
		hs = slices.DeleteFunc(hs, func(h string) bool { _, _, ok := e.RoutedBy(h); return ok && !e.AutoOff(h) })
		if len(hs) == 0 {
			return []RelatedResult{}, nil
		}
	}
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
		if add && !auto && r.Verdict == "open" && parent != "" && parent != h { // keep it in the tree, as Off
			toAdd = append(toAdd, settings.Site{Domain: h, Method: settings.MethodOff, Parent: parent, Status: "open"})
		}
		out = append(out, r)
	}
	if len(toAdd) > 0 {
		haveSites := e.Sites()
		_, err := e.Store.Update(func(st *settings.Settings) error {
			st.Sites = ensureParent(st.Sites, haveSites, parent)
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
	if method == "remove" { // undo: used by "Heal page" when a change didn't help
		_, err := e.Store.Update(func(st *settings.Settings) error {
			for _, h := range hs {
				st.Sites = dropSite(st.Sites, h)
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
		e.ApplySoon()
		return len(hs), nil
	}
	if method != settings.MethodDesync && method != settings.MethodOff {
		method = settings.MethodTunnel
	}
	if p, err := settings.NormalizeDomain(parent); err == nil {
		parent = settings.RuleDomain(p)
	} else {
		parent = ""
	}
	haveSites := e.Sites()
	_, err := e.Store.Update(func(st *settings.Settings) error {
		st.Sites = ensureParent(st.Sites, haveSites, parent)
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

// ensureParent makes sure the page a link came from is in the list, so the
// link appears as its child. A page that works on its own is added as Off.
func ensureParent(local, all []settings.Site, parent string) []settings.Site {
	if parent == "" {
		return local
	}
	for _, s := range all {
		if s.Domain == parent {
			return local
		}
	}
	return append(local, settings.Site{Domain: parent, Method: settings.MethodOff, Status: "open"})
}

// RoutedBy returns the list entry that covers host and how it is handled
// ("off", "desync" or "tunnel"). The most specific entry wins.
func (e *Engine) RoutedBy(host string) (domain, method string, ok bool) {
	best := -1
	for _, s := range e.Sites() {
		if (host == s.Domain || strings.HasSuffix(host, "."+s.Domain)) && len(s.Domain) > best {
			best, domain, method, ok = len(s.Domain), s.Domain, s.Effective(), true
		}
	}
	return
}

// PageSites lists the entries that belong to a page: the page's own entry
// and everything filed under it, whether or not it fails right now.
func (e *Engine) PageSites(page string) []settings.Site {
	var out []settings.Site
	for _, s := range e.Sites() {
		if s.Domain == page || s.Parent == page {
			out = append(out, s)
		}
	}
	return out
}

// AutoOff reports that host is only covered by a parent the app itself filed
// as Off (a page that opens fine), so its blocked subdomains may still be
// handled. Anything the user set stays untouched.
func (e *Engine) AutoOff(host string) bool {
	d, _, ok := e.RoutedBy(host)
	if !ok || d == host {
		return false
	}
	for _, s := range e.Sites() {
		if s.Domain == d {
			return s.Method == settings.MethodOff && s.Status == "open"
		}
	}
	return false
}
