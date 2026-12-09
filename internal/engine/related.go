package engine

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/desync"
	"github.com/usamagulzar/liberationdpi/internal/probe"
	"github.com/usamagulzar/liberationdpi/internal/settings"
)

// RelatedResult is one other domain a site depends on.
type RelatedResult struct {
	Host    string `json:"host"`
	Domain  string `json:"domain"`  // what is (or would be) added to the list
	Verdict string `json:"verdict"` // open | desync | tunnel | unreachable
	Added   bool   `json:"added"`
}

const maxCandidates = 40

var (
	hostRe   = regexp.MustCompile(`(?i)(?:https?:)?(?:\\?/){2}([a-z0-9][a-z0-9.-]{0,200}\.[a-z]{2,24})(?::\d+)?\.?(?:[/"'\s)?#\\<>]|$)`)
	scriptRe = regexp.MustCompile(`(?i)<script[^>]+src=["']([^"']+)["']`)
	styleRe  = regexp.MustCompile(`(?i)<link[^>]+href=["']([^"']+\.css[^"']*)["']`)

	// Hosts that appear in markup as identifiers or documentation, not as
	// servers the page talks to.
	noiseHosts = map[string]bool{
		"w3.org": true, "schema.org": true, "ogp.me": true, "purl.org": true, "xmlns.com": true,
		"mozilla.org": true, "apache.org": true, "example.com": true, "example.org": true,
		"whatwg.org": true, "json-schema.org": true, "reactjs.org": true, "react.dev": true,
		"creativecommons.org": true, "sentry.io": true, "gnu.org": true, "opensource.org": true,
	}
	fileExt = map[string]bool{"js": true, "css": true, "png": true, "jpg": true, "jpeg": true, "gif": true,
		"svg": true, "webp": true, "json": true, "html": true, "php": true, "ico": true, "map": true,
		"woff": true, "woff2": true, "ttf": true, "mp4": true, "txt": true, "xml": true}
)

func extractHosts(text string) []string {
	var out []string
	for _, m := range hostRe.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.ToLower(m[1]))
	}
	return out
}

func assetURLs(base, html string) []string {
	bu, err := url.Parse(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, re := range []*regexp.Regexp{scriptRe, styleRe} {
		for _, m := range re.FindAllStringSubmatch(html, -1) {
			if u, err := bu.Parse(m[1]); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
				out = append(out, u.String())
			}
		}
	}
	return out
}

// usable filters and normalises candidate hosts: valid, not noise, not
// already covered by a rule, de-duplicated, capped.
func usable(hosts []string, existing []settings.Site, self string) []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range hosts {
		h, err := settings.NormalizeDomain(h)
		if err != nil || seen[h] {
			continue
		}
		seen[h] = true
		l := strings.Split(h, ".")
		if fileExt[l[len(l)-1]] || noiseHosts[settings.BaseDomain(h)] || h == self {
			continue
		}
		if settings.Covers(existing, h) {
			continue
		}
		out = append(out, h)
	}
	sort.Strings(out)
	if len(out) > maxCandidates {
		out = out[:maxCandidates]
	}
	return out
}

func withRedirects(c *http.Client) *http.Client {
	cc := *c
	cc.CheckRedirect = nil
	return &cc
}

// pageHosts downloads a site's home page plus a few scripts/stylesheets and
// returns every host they mention.
func pageHosts(ctx context.Context, c *http.Client, domain string) []string {
	c = withRedirects(c)
	base := "https://" + domain + "/"
	html, err := probe.Body(ctx, c, base, 2<<20)
	if err != nil || html == "" {
		return nil
	}
	hosts := extractHosts(html)
	assets := assetURLs(base, html)
	// Same-site assets first: they hold the API and CDN hostnames.
	sort.SliceStable(assets, func(i, j int) bool {
		return strings.Contains(assets[i], domain) && !strings.Contains(assets[j], domain)
	})
	if len(assets) > 8 {
		assets = assets[:8]
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range assets {
		if u, err := url.Parse(a); err == nil {
			hosts = append(hosts, strings.ToLower(u.Hostname()))
		}
		wg.Add(1)
		go func(a string) {
			defer wg.Done()
			if body, err := probe.Body(ctx, c, a, 1<<20); err == nil {
				hs := extractHosts(body)
				mu.Lock()
				hosts = append(hosts, hs...)
				mu.Unlock()
			}
		}(a)
	}
	wg.Wait()
	return hosts
}

// scanHosts fetches a site's page over whichever path works: direct, then
// desync, then the tunnel. The caller holds e.op with desync stopped.
func (e *Engine) scanHosts(ctx context.Context, domain, strategy string) []string {
	direct := e.directClient()
	if h := pageHosts(ctx, direct, domain); len(h) > 0 {
		return h
	}
	s := e.Store.Get()
	if s.Desync && desync.Available() && e.ensureDesync(ctx) == nil {
		if e.desync.Start(strategy, false) == nil {
			h := pageHosts(ctx, direct, domain)
			e.desync.Stop()
			if len(h) > 0 {
				return h
			}
		}
	}
	if e.coreUp() {
		return pageHosts(ctx, probe.ProxyClient(e.probe()), domain)
	}
	return nil
}

func parallel[T any](limit int, items []T, fn func(T)) {
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for _, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(it T) {
			defer wg.Done()
			defer func() { <-sem }()
			fn(it)
		}(it)
	}
	wg.Wait()
}

// classifyLocked tests each host on the ladder (direct → desync → tunnel) and
// returns open | desync | tunnel | unreachable per host. The caller holds
// e.op; desync is left stopped and the caller restores it.
func (e *Engine) classifyLocked(ctx context.Context, cands []string, strategy string) map[string]string {
	s := e.Store.Get()
	e.desync.Stop()
	verdict := make(map[string]string, len(cands))
	for _, h := range cands {
		verdict[h] = "unreachable"
	}
	var mu sync.Mutex
	var failing []string
	direct := e.directClient()
	parallel(8, cands, func(h string) {
		if probe.Reach(ctx, direct, h).OK {
			mu.Lock()
			verdict[h] = "open"
			mu.Unlock()
			return
		}
		mu.Lock()
		failing = append(failing, h)
		mu.Unlock()
	})

	if len(failing) > 0 && s.Desync && desync.Available() && e.ensureDesync(ctx) == nil {
		if e.desync.Start(strategy, false) == nil {
			var still []string
			parallel(8, failing, func(h string) {
				if probe.Reach(ctx, direct, h).OK {
					mu.Lock()
					verdict[h] = "desync"
					mu.Unlock()
					return
				}
				mu.Lock()
				still = append(still, h)
				mu.Unlock()
			})
			e.desync.Stop()
			failing = still
		}
	}
	if len(failing) > 0 && e.coreUp() {
		pc := probe.ProxyClient(e.probe())
		parallel(6, failing, func(h string) {
			if probe.Reach(ctx, pc, h).OK {
				mu.Lock()
				verdict[h] = "tunnel"
				mu.Unlock()
			}
		})
	}
	return verdict
}

// discoverLocked classifies candidate hosts found under a main site (parent)
// and records them: blocked ones are routed, open ones are kept for the tree
// but need no routing. The caller holds e.op.
func (e *Engine) discoverLocked(ctx context.Context, hosts []string, add bool, strategy, parent string) []RelatedResult {
	cands := usable(hosts, e.Sites(), parent)
	if len(cands) == 0 {
		return nil
	}
	verdict := e.classifyLocked(ctx, cands, strategy)
	out := make([]RelatedResult, 0, len(cands))
	var toAdd []settings.Site
	for _, h := range cands {
		r := RelatedResult{Host: h, Domain: settings.RuleDomain(h), Verdict: verdict[h]}
		if add {
			switch r.Verdict {
			case "desync", "tunnel":
				toAdd = append(toAdd, settings.Site{Domain: r.Domain, Method: r.Verdict, Parent: parent, Status: r.Verdict})
				r.Added = true
			case "open":
				if parent != "" { // keep it in the tree, but it is not routed
					toAdd = append(toAdd, settings.Site{Domain: r.Domain, Method: settings.MethodTunnel, Parent: parent, Status: "open"})
				}
			}
		}
		out = append(out, r)
	}
	if len(toAdd) > 0 {
		_, err := e.Store.Update(func(st *settings.Settings) error {
			st.Sites = append(st.Sites, toAdd...)
			for _, a := range toAdd {
				st.Removed = without(st.Removed, a.Domain)
			}
			return nil
		})
		if err != nil {
			for i := range out {
				out[i].Added = false
			}
		}
	}
	order := map[string]int{"desync": 0, "tunnel": 1, "unreachable": 2, "open": 3}
	sort.SliceStable(out, func(i, j int) bool { return order[out[i].Verdict] < order[out[j].Verdict] })
	e.Log.Printf("related domains: %d checked, %d added", len(out), countAdded(out))
	return out
}

func countAdded(r []RelatedResult) int {
	n := 0
	for _, x := range r {
		if x.Added {
			n++
		}
	}
	return n
}

func (e *Engine) restoreDesync() {
	_ = e.applyDesync(context.Background(), e.Store.Get())
}

// Related scans a site's page for the other domains it needs and adds the
// ones that are blocked.
func (e *Engine) Related(ctx context.Context, raw string, add bool) ([]RelatedResult, error) {
	domain, err := settings.NormalizeDomain(raw)
	if err != nil {
		return nil, err
	}
	e.op.Lock()
	defer e.op.Unlock()
	defer e.restoreDesync()
	e.desync.Stop()
	s := e.Store.Get()
	hosts := e.scanHosts(ctx, domain, s.DesyncStrategy)
	if len(hosts) == 0 {
		return nil, errors.New("couldn't load " + domain + " to scan it; check it opens first (Diagnose)")
	}
	res := e.discoverLocked(ctx, hosts, add, s.DesyncStrategy, domain)
	if add && countAdded(res) > 0 {
		go func() { _ = e.Apply(context.Background()) }()
	}
	return res, nil
}

// Learn records every domain this computer connects to for a while (the
// user browses the blocked site meanwhile), then classifies and adds the
// blocked ones. It works best with whole-device mode on, which routes all
// apps through the engine so their connections are visible.
func (e *Engine) Learn(ctx context.Context, seconds int, add bool) ([]RelatedResult, int, error) {
	ctrl := e.controller()
	if ctrl == nil {
		return nil, 0, errors.New("engine is not running")
	}
	if seconds < 10 {
		seconds = 10
	}
	if seconds > 90 {
		seconds = 90
	}
	self := ""
	if exe, err := os.Executable(); err == nil {
		self = strings.ToLower(filepath.Base(exe))
	}
	seen := map[string]bool{}
	var hosts []string
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
capture:
	for {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		conns, err := ctrl.Connections(cctx)
		cancel()
		if err == nil {
			for _, c := range conns {
				if c.Host == "" || seen[c.Host] || strings.ToLower(c.Process) == self {
					continue
				}
				seen[c.Host] = true
				hosts = append(hosts, c.Host)
			}
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-tick.C:
		}
		if time.Now().After(deadline) {
			break capture
		}
	}
	e.op.Lock()
	defer e.op.Unlock()
	defer e.restoreDesync()
	res := e.discoverLocked(ctx, hosts, add, e.Store.Get().DesyncStrategy, "")
	if add && countAdded(res) > 0 {
		go func() { _ = e.Apply(context.Background()) }()
	}
	return res, len(hosts), nil
}
