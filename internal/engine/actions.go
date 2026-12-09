package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/core"
	"github.com/usamagulzar/liberationdpi/internal/desync"
	"github.com/usamagulzar/liberationdpi/internal/fetch"
	"github.com/usamagulzar/liberationdpi/internal/probe"
	"github.com/usamagulzar/liberationdpi/internal/settings"
)

// Diagnosis is the result of testing one site on each tier.
type Diagnosis struct {
	Domain   string        `json:"domain"`
	Direct   *probe.Result `json:"direct,omitempty"`
	Desync   *probe.Result `json:"desync,omitempty"`
	Strategy string        `json:"strategy,omitempty"`
	Tunnel   *probe.Result `json:"tunnel,omitempty"`
	Verdict  string        `json:"verdict"` // open | desync | tunnel | unreachable
	Summary  string        `json:"summary"`
	Added    bool          `json:"added"`
	// Related are other domains the page depends on (images, APIs, CDNs).
	Related []RelatedResult `json:"related,omitempty"`
}

func (e *Engine) directClient() *http.Client {
	e.mu.Lock()
	tun := e.st.TUNActive && e.proc != nil
	e.mu.Unlock()
	// With TUN on, the engine already resolves over DoH for our process.
	return probe.DirectClient(!tun)
}

// Diagnose walks the escalation ladder for one domain: direct → desync →
// tunnel, and (if add is true) saves the cheapest method that works.
func (e *Engine) Diagnose(ctx context.Context, raw string, add bool) (*Diagnosis, error) {
	domain, err := settings.NormalizeDomain(raw)
	if err != nil {
		return nil, err
	}
	e.op.Lock()
	defer e.op.Unlock()
	s := e.Store.Get()
	d := &Diagnosis{Domain: domain}

	// Pause desync so the first test sees the raw ISP path.
	wasRunning := e.desync.Running()
	e.desync.Stop()
	defer func() {
		if wasRunning || s.Desync {
			_ = e.applyDesync(context.Background(), e.Store.Get())
		}
	}()

	direct := e.directClient()
	r := probe.Reach(ctx, direct, domain)
	d.Direct = &r
	if r.OK {
		d.Verdict, d.Summary = "open", "Not blocked: it opens directly, nothing to do."
		return d, nil
	}

	if desync.Available() && s.Desync {
		if err := e.ensureDesync(ctx); err == nil {
			order := []string{s.DesyncStrategy}
			for _, st := range desync.Strategies {
				if st.ID != s.DesyncStrategy {
					order = append(order, st.ID)
				}
			}
			others := e.desyncDomains()
			for _, id := range order {
				if err := e.desync.Start(id, false); err != nil {
					continue
				}
				rr := probe.Reach(ctx, direct, domain)
				if rr.OK && id != s.DesyncStrategy && !e.allPass(ctx, direct, others) {
					rr.OK = false // would break sites that already work
				}
				if rr.OK {
					d.Desync, d.Strategy = &rr, id
					break
				}
				d.Desync = &rr
			}
			e.desync.Stop()
		} else {
			e.Log.Printf("desync unavailable for diagnosis: %v", err)
		}
	}
	if d.Desync != nil && d.Desync.OK {
		d.Verdict = "desync"
		d.Summary = "Unblocked by DPI desync: goes direct with reshaped packets, no third-party server sees it."
		if d.Strategy != s.DesyncStrategy {
			d.Summary += " Switched desync strategy to " + d.Strategy + "."
		}
	} else if e.coreUp() {
		rr := probe.Reach(ctx, probe.ProxyClient(e.probe()), domain)
		d.Tunnel = &rr
		if rr.OK {
			d.Verdict, d.Summary = "tunnel", "Needs the tunnel: it will go through "+e.exitLabel()+"."
		}
	}
	if d.Verdict == "" {
		d.Verdict, d.Summary = "unreachable", "Could not reach it on any path. The site may be down, or every exit is blocked right now."
	}
	if add && (d.Verdict == "desync" || d.Verdict == "tunnel") {
		method := settings.MethodTunnel
		if d.Verdict == "desync" {
			method = settings.MethodDesync
		}
		strategy := s.DesyncStrategy
		_, err := e.Store.Update(func(st *settings.Settings) error {
			st.Sites = append(st.Sites, settings.Site{Domain: domain, Method: method, Status: d.Verdict})
			st.Removed = without(st.Removed, domain)
			if d.Strategy != "" {
				st.DesyncStrategy = d.Strategy
				strategy = d.Strategy
			}
			return nil
		})
		if err == nil {
			d.Added = true
			// A site rarely works alone: find the images/API/CDN domains it
			// loads and unblock those too.
			if hosts := e.scanHosts(ctx, domain, strategy); len(hosts) > 0 {
				d.Related = e.discoverLocked(ctx, hosts, true, strategy, domain)
			}
			go func() { _ = e.Apply(context.Background()) }()
		}
	}
	return d, nil
}

func (e *Engine) exitLabel() string {
	st := e.Store.Get()
	switch {
	case e.warpProfile() != nil && st.WARP && st.PublicNodes:
		return "Cloudflare WARP (public nodes as backup)"
	case e.warpProfile() != nil && st.WARP:
		return "Cloudflare WARP"
	}
	return "public nodes"
}

func (e *Engine) allPass(ctx context.Context, c *http.Client, domains []string) bool {
	for _, d := range domains {
		if !probe.Reach(ctx, c, d).OK {
			return false
		}
	}
	return true
}

func without(list []string, x string) []string {
	out := list[:0:0]
	for _, v := range list {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

// TuneResult is one strategy's score.
type TuneResult struct {
	Strategy string `json:"strategy"`
	Label    string `json:"label"`
	Passed   int    `json:"passed"`
	Total    int    `json:"total"`
	Error    string `json:"error,omitempty"`
}

// AutoTune tries every desync strategy against the desync sites (or the
// given test domains) and keeps the one that unblocks the most.
func (e *Engine) AutoTune(ctx context.Context, extra []string) ([]TuneResult, string, error) {
	if !desync.Available() {
		return nil, "", errors.New("DPI desync needs Windows on x64")
	}
	e.op.Lock()
	defer e.op.Unlock()
	if err := e.ensureDesync(ctx); err != nil {
		return nil, "", err
	}
	targets := e.desyncDomains()
	for _, x := range extra {
		if d, err := settings.NormalizeDomain(x); err == nil {
			targets = append(targets, d)
		}
	}
	if len(targets) == 0 {
		return nil, "", errors.New("add at least one desync site (or a test domain) first")
	}
	c := e.directClient()
	var out []TuneResult
	best, bestScore := "", -1
	for _, st := range desync.Strategies {
		tr := TuneResult{Strategy: st.ID, Label: st.Label, Total: len(targets)}
		if err := e.desync.Start(st.ID, false); err != nil {
			tr.Error = err.Error()
			out = append(out, tr)
			continue
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, d := range targets {
			wg.Add(1)
			go func(d string) {
				defer wg.Done()
				if probe.Reach(ctx, c, d).OK {
					mu.Lock()
					tr.Passed++
					mu.Unlock()
				}
			}(d)
		}
		wg.Wait()
		out = append(out, tr)
		if tr.Passed > bestScore {
			best, bestScore = st.ID, tr.Passed
		}
		if tr.Passed == tr.Total {
			break // first perfect strategy wins (the list is ordered by preference)
		}
	}
	e.desync.Stop()
	if best != "" && bestScore > 0 {
		_, _ = e.Store.Update(func(s *settings.Settings) error { s.DesyncStrategy = best; return nil })
	}
	_ = e.applyDesync(ctx, e.Store.Get())
	return out, best, nil
}

// Option is one selectable exit.
type Option struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Delay int    `json:"delay"`
	Group bool   `json:"group"`
}

// Exits lists what the Exit group can use.
func (e *Engine) Exits(ctx context.Context) (string, []Option, error) {
	ctrl := e.controller()
	if ctrl == nil {
		return "", nil, errors.New("engine is not running")
	}
	px, err := ctrl.Proxies(ctx)
	if err != nil {
		return "", nil, err
	}
	g, ok := px[core.GroupExit]
	if !ok {
		return "", nil, errors.New("exit group missing")
	}
	var opts []Option
	for _, n := range g.All {
		p := px[n]
		isGroup := len(p.All) > 0
		opts = append(opts, Option{Name: n, Type: p.Type, Delay: p.LastDelay(), Group: isGroup})
	}
	sort.SliceStable(opts, func(i, j int) bool {
		if opts[i].Group != opts[j].Group {
			return opts[i].Group
		}
		if !opts[i].Group {
			a, b := opts[i].Delay, opts[j].Delay
			if (a == 0) != (b == 0) {
				return a != 0
			}
			return a < b
		}
		return false
	})
	if len(opts) > 400 {
		opts = opts[:400]
	}
	return g.Now, opts, nil
}

// SelectExit pins the Exit group to name ("Smart-Exit" = automatic).
func (e *Engine) SelectExit(ctx context.Context, name string) error {
	ctrl := e.controller()
	if ctrl == nil {
		return errors.New("engine is not running")
	}
	if err := ctrl.Select(ctx, core.GroupExit, name); err != nil {
		return err
	}
	go e.checkHealth(context.Background())
	return nil
}

// TestDelays health-checks all exits.
func (e *Engine) TestDelays(ctx context.Context) error {
	ctrl := e.controller()
	if ctrl == nil {
		return errors.New("engine is not running")
	}
	_, err := ctrl.GroupDelay(ctx, core.GroupExit, 5000)
	go e.checkHealth(context.Background())
	return err
}

// SpeedTest measures download speed through the current exit.
func (e *Engine) SpeedTest(ctx context.Context) (float64, error) {
	if !e.coreUp() {
		return 0, errors.New("engine is not running")
	}
	return probe.Speed(ctx, probe.ProxyClient(e.probe()), 10_000_000)
}

// FastResult is one candidate in FindFastest.
type FastResult struct {
	Name  string  `json:"name"`
	Delay int     `json:"delay"`
	Mbps  float64 `json:"mbps"`
	Error string  `json:"error,omitempty"`
}

// FindFastest ping-tests every exit, speed-tests the five quickest and pins
// the one with the best real throughput.
func (e *Engine) FindFastest(ctx context.Context) ([]FastResult, string, error) {
	e.op.Lock()
	defer e.op.Unlock()
	ctrl := e.controller()
	if ctrl == nil {
		return nil, "", errors.New("engine is not running")
	}
	delays, err := ctrl.GroupDelay(ctx, core.GroupExit, 4000)
	if err != nil {
		return nil, "", err
	}
	type cand struct {
		name  string
		delay int
	}
	var cs []cand
	for n, d := range delays {
		if d > 0 && n != core.GroupSmart && n != core.GroupNodesFall {
			cs = append(cs, cand{n, d})
		}
	}
	if len(cs) == 0 {
		return nil, "", errors.New("no exit answered the ping test")
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].delay < cs[j].delay })
	if len(cs) > 5 {
		cs = cs[:5]
	}
	var out []FastResult
	best, bestMbps := "", 0.0
	for _, c := range cs {
		fr := FastResult{Name: c.name, Delay: c.delay}
		if err := ctrl.Select(ctx, core.GroupExit, c.name); err != nil {
			fr.Error = err.Error()
			out = append(out, fr)
			continue
		}
		mbps, err := probe.Speed(ctx, probe.ProxyClient(e.probe()), 4_000_000)
		if err != nil && mbps == 0 {
			fr.Error = err.Error()
		}
		fr.Mbps = mbps
		out = append(out, fr)
		if mbps > bestMbps {
			best, bestMbps = c.name, mbps
		}
	}
	if best == "" {
		_ = ctrl.Select(ctx, core.GroupExit, core.GroupSmart)
		return out, "", errors.New("no candidate completed a speed test; back on automatic")
	}
	_ = ctrl.Select(ctx, core.GroupExit, best)
	go e.checkHealth(context.Background())
	return out, best, nil
}

// SourceResult is a subscription feed check.
type SourceResult struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Ms     int    `json:"ms"`
	Nodes  int    `json:"nodes"`
	OK     bool   `json:"ok"`
}

// TestSources downloads each subscription directly and checks its format.
func (e *Engine) TestSources(ctx context.Context) []SourceResult {
	s := e.Store.Get()
	out := make([]SourceResult, len(s.Providers))
	var wg sync.WaitGroup
	for i, p := range s.Providers {
		wg.Add(1)
		go func(i int, p settings.Provider) {
			defer wg.Done()
			start := time.Now()
			txt, err := fetch.GetText(ctx, e.httpClient(20*time.Second), p.URL)
			via := ""
			if err != nil && e.coreUp() {
				txt, err = fetch.GetText(ctx, fetch.Client(e.probe(), 20*time.Second), p.URL)
				via = " (via tunnel)"
			}
			r := SourceResult{Name: p.Name, Ms: int(time.Since(start).Milliseconds())}
			switch {
			case err != nil:
				r.Status = "unreachable: " + err.Error()
			case !strings.Contains(txt, "proxies:"):
				r.Status = "not a Clash/Mihomo subscription"
			default:
				r.Nodes = strings.Count(txt, "name:")
				r.Status, r.OK = "OK"+via, true
			}
			out[i] = r
		}(i, p)
	}
	wg.Wait()
	return out
}

// RegisterWarp creates a fresh WARP device and reapplies.
func (e *Engine) RegisterWarp(ctx context.Context) error {
	e.op.Lock()
	err := e.registerWarp(ctx, 0)
	if err != nil && e.coreUp() {
		err = e.registerWarp(ctx, e.probe())
	}
	e.op.Unlock()
	if err != nil {
		return fmt.Errorf("WARP registration failed: %w", err)
	}
	_, _ = e.Store.Update(func(s *settings.Settings) error { s.WARP = true; return nil })
	return e.Apply(ctx)
}
