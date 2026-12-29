package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/core"
	"github.com/usamagulzar/liberationdpi/internal/desync"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/settings"
)

// runState remembers what the live engine runs, to tell a rule-only change
// (applied live) from one that needs a restart.
type runState struct {
	fingerprint string
	sets        map[string]string
}

// options is everything about the config except the per-run secrets.
func (e *Engine) options() core.Options {
	exe, _ := os.Executable()
	sites := e.Sites()
	o := core.Options{ExeName: filepath.Base(exe), Warp: e.warpProfile(),
		Sites: settings.Active(sites), Direct: settings.OffSites(sites)}
	if e.Nodes != nil {
		o.Nodes = e.Nodes.List()
	}
	return o
}

// fingerprint is the config with secrets, ports and site rules taken out.
func fingerprint(s settings.Settings, o core.Options) string {
	o.Secret, o.ControllerPort, o.ProbePort, o.Sites, o.Direct = "", 0, 0, nil, nil
	b, err := core.Build(s, o)
	if err != nil {
		return ""
	}
	return string(b)
}

func (e *Engine) writeSets(sets map[string]string) error {
	if err := os.MkdirAll(filepath.Join(e.P.Core, "rules"), 0o700); err != nil {
		return err
	}
	for name, body := range sets {
		if err := paths.WriteFileAtomic(filepath.Join(e.P.Core, filepath.FromSlash(core.SetPath(name))), []byte(body), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func setsLoaded(ctx context.Context, ctrl *core.Controller) error {
	var last error
	for i := 0; i < 10; i++ {
		counts, err := ctrl.RuleSetCounts(ctx)
		if err == nil {
			missing := ""
			for _, n := range core.SetNames {
				if counts[n] == 0 {
					missing = n
				}
			}
			if missing == "" {
				return nil
			}
			err = errors.New("rule set " + missing + " did not load")
		}
		last = err
		time.Sleep(200 * time.Millisecond)
	}
	return last
}

// hotApply updates a running engine when only the site list differs. It
// reports false when a full apply is needed. The caller holds e.op.
func (e *Engine) hotApply(ctx context.Context) bool {
	ctrl := e.controller()
	if ctrl == nil || !e.coreUp() || e.running.fingerprint == "" {
		return false
	}
	s := e.Store.Get()
	if s.Mode == settings.ModeOff {
		return false
	}
	s, _ = e.effective(s)
	o := e.options()
	if fingerprint(s, o) != e.running.fingerprint {
		return false
	}
	sets := core.RuleSets(s, o)
	var changed []string
	domains := map[string]bool{}
	for _, n := range core.SetNames {
		if sets[n] == e.running.sets[n] {
			continue
		}
		changed = append(changed, n)
		for _, d := range diffLines(e.running.sets[n], sets[n]) {
			domains[d] = true
		}
	}
	if len(changed) == 0 {
		return true
	}
	if err := e.writeSets(sets); err != nil {
		return false
	}
	for _, n := range changed {
		if err := ctrl.UpdateRuleSet(ctx, n); err != nil {
			e.Log.Printf("live rule update failed: %v", err)
			return false
		}
	}
	e.running.sets = sets
	if slices.ContainsFunc(changed, func(n string) bool { return strings.HasSuffix(n, "desync") }) {
		if err := e.applyDesync(ctx, s); err != nil {
			e.Log.Printf("DPI desync: %v", err)
		}
	} else if s.Desync && desync.Available() && !e.desync.Running() {
		_ = e.applyDesync(ctx, s)
	}
	// Drop only the connections whose route just changed.
	closed := 0
	if conns, err := ctrl.Connections(ctx); err == nil {
		for _, c := range conns {
			for d := range domains {
				if c.Host == d || strings.HasSuffix(c.Host, "."+d) {
					if ctrl.CloseConnection(ctx, c.ID) == nil {
						closed++
					}
					break
				}
			}
		}
	}
	e.Log.Printf("rules updated live (%d domains changed, %d connections renewed)", len(domains), closed)
	e.Changed()
	return true
}

// diffLines returns the domains present in only one of two sets.
func diffLines(a, b string) []string {
	in := map[string]int{}
	for _, l := range strings.Fields(a) {
		in[l] |= 1
	}
	for _, l := range strings.Fields(b) {
		in[l] |= 2
	}
	var out []string
	for l, v := range in {
		if v != 3 {
			out = append(out, strings.TrimPrefix(l, "+."))
		}
	}
	return out
}
