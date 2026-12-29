package engine

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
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

// Timeouts for classification: blocking shows within a few seconds, so
// waiting longer only makes "Auto test" feel slow.
const (
	probeTimeout = 6 * time.Second
	hedgeAfter   = 1200 * time.Millisecond // start the tunnel probe if direct is slow
)

// geoBlocked are answers a site gives when it refuses a region rather than the
// network blocking it; another exit may get the real page.
func geoBlocked(code int) bool { return code == 403 || code == 451 }

// reachHedged probes a host directly and, if that is slow, failing or
// refused, through the tunnel at the same time.
func reachHedged(ctx context.Context, direct, tunnel *http.Client, h string) (d, t probe.Result) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	dc := make(chan probe.Result, 1)
	tc := make(chan probe.Result, 1)
	go func() { dc <- probe.Reach(ctx, direct, h) }()
	started := false
	start := func() {
		if tunnel != nil && !started {
			started = true
			go func() { tc <- probe.Reach(ctx, tunnel, h) }()
		}
	}
	timer := time.NewTimer(hedgeAfter)
	defer timer.Stop()
	for done := false; !done; {
		select {
		case d = <-dc:
			done = true
		case <-timer.C:
			start()
		}
	}
	if d.OK && !geoBlocked(d.Code) {
		return d, t // works as it is; the tunnel answer doesn't matter
	}
	start()
	if started {
		t = <-tc
	}
	return d, t
}

// verdictFor decides between leaving a host alone, the tunnel, or giving up.
// DPI bypass is checked separately for hosts that fail directly.
func verdictFor(d, t probe.Result) string {
	switch {
	case d.OK && geoBlocked(d.Code) && t.OK && t.Code < 400:
		return "tunnel"
	case d.OK:
		return "open"
	case t.OK:
		return "tunnel"
	}
	return "unreachable"
}

// classifyLocked tests each host and returns open | desync | tunnel |
// unreachable. Desync (no third party) is preferred over the tunnel. The
// caller holds e.op and restores desync afterwards.
func (e *Engine) classifyLocked(ctx context.Context, cands []string, strategy string) map[string]string {
	s := e.Store.Get()
	// A running bypass would make its own sites look open directly. Only
	// pause it when one of the hosts is affected, so testing doesn't
	// interrupt anything else.
	listed := e.desyncDomains()
	for _, h := range cands {
		if slices.ContainsFunc(listed, func(d string) bool { return h == d || strings.HasSuffix(h, "."+d) }) {
			e.desync.Stop()
			break
		}
	}
	verdict := make(map[string]string, len(cands))
	var mu sync.Mutex
	var failing []string
	direct := e.directClient()
	var tunnel *http.Client
	if e.coreUp() {
		tunnel = probe.ProxyClient(e.probe())
	}
	parallel(12, cands, func(h string) {
		d, t := reachHedged(ctx, direct, tunnel, h)
		mu.Lock()
		defer mu.Unlock()
		verdict[h] = verdictFor(d, t)
		if !d.OK {
			failing = append(failing, h)
		}
	})

	if len(failing) > 0 && s.Desync && desync.Available() && e.ensureDesync(ctx) == nil {
		e.desync.Stop()
		if e.desync.Start(strategy, false) == nil {
			parallel(12, failing, func(h string) {
				c, cancel := context.WithTimeout(ctx, probeTimeout)
				defer cancel()
				if probe.Reach(c, direct, h).OK {
					mu.Lock()
					verdict[h] = "desync"
					mu.Unlock()
				}
			})
			e.desync.Stop()
		}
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
		e.ApplySoon()
	}
	return res, nil
}
