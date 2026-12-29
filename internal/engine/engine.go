// Package engine orchestrates the tiers: direct → DPI desync → WARP →
// community nodes, and keeps them healthy.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/core"
	"github.com/usamagulzar/liberationdpi/internal/desync"
	"github.com/usamagulzar/liberationdpi/internal/fetch"
	"github.com/usamagulzar/liberationdpi/internal/nodes"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/settings"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
	"github.com/usamagulzar/liberationdpi/internal/update"
	"github.com/usamagulzar/liberationdpi/internal/warp"
)

// RemoteListURL is the shared, community-maintained list of blocked sites.
const RemoteListURL = "https://raw.githubusercontent.com/usamagulzar/LiberationDPI/main/lists/blocked.txt"

// Phases.
const (
	PhaseStarting   = "starting"
	PhaseInstalling = "installing"
	PhaseRunning    = "running"
	PhaseDegraded   = "degraded"
	PhaseStopped    = "stopped"
	PhaseError      = "error"
)

// Pending is a download waiting for the user to accept its hash.
type Pending struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// Status is the live state shown in the UI and tray.
type Status struct {
	Phase           string   `json:"phase"`
	Message         string   `json:"message"`
	CoreVersion     string   `json:"coreVersion"`
	CoreRunning     bool     `json:"coreRunning"`
	DesyncRunning   bool     `json:"desyncRunning"`
	DesyncAvailable bool     `json:"desyncAvailable"`
	DesyncStrategy  string   `json:"desyncStrategy"`
	WarpReady       bool     `json:"warpReady"`
	TUNActive       bool     `json:"tunActive"`
	Exit            string   `json:"exit"`
	Route           []string `json:"route"`
	ExitDelay       int      `json:"exitDelay"`
	OnCommunity     bool     `json:"onCommunity"`
	Nodes           int      `json:"nodes"`
	Pending         *Pending `json:"pending,omitempty"`
	Legacy          bool     `json:"legacy"`
	Admin           bool     `json:"admin"`
	Warnings        []string `json:"warnings"`
}

// Engine owns every moving part.
type Engine struct {
	P       paths.Paths
	Store   *settings.Store
	Version string
	Log     *Log
	Notify  func(title, text string, warn bool)
	Changed func() // status changed (tray refresh)

	op        sync.Mutex // serializes start/stop/apply/diagnose
	scan      scanState
	exitKind  string      // "warp" | "public": the last exit seen, to notice switches
	soon      *time.Timer // pending ApplySoon
	applies   []time.Time // recent apply() starts, to stop restart loops
	closed    bool        // set by Close
	running   runState    // what the live engine was started with (guarded by op)
	holdUntil time.Time   // apply() is refused until then after a restart storm

	mu         sync.Mutex
	st         Status
	proc       *core.Process
	ctrl       *core.Controller
	probePort  int
	desync     *desync.Runner
	warp       *warp.Profile
	Nodes      *nodes.Store
	remote     []settings.Site
	wantRun    bool
	restarts   int
	failStreak int
	nextRetry  time.Time
	warpFailed time.Time
	upd        *update.Info
	updNotice  string
	lastRemote time.Time
	lastUpdChk time.Time
}

// New creates an engine (nothing runs until Start).
func New(p paths.Paths, store *settings.Store, version string, log *Log) *Engine {
	e := &Engine{P: p, Store: store, Version: version, Log: log,
		Notify: func(string, string, bool) {}, Changed: func() {}}
	e.desync = desync.NewRunner(p, log.Writer("desync"))
	e.st = Status{Phase: PhaseStarting, Message: "Starting…",
		DesyncAvailable: desync.Available(), Admin: sysx.IsAdmin(), Legacy: sysx.LegacyInstalled()}
	ns, err := nodes.Open(p)
	if err != nil {
		log.Printf("saved servers unreadable: %v", err)
	}
	e.Nodes = ns
	if prof, err := warp.Load(p); err == nil {
		e.warp = prof
	} else {
		log.Printf("WARP profile unreadable, will re-register: %v", err)
	}
	e.remote = e.loadCachedRemote()
	return e
}

// Status returns a snapshot.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.st
	s.Route = append([]string(nil), e.st.Route...)
	s.Warnings = append([]string(nil), e.st.Warnings...)
	s.CoreRunning = e.proc != nil && !isDone(e.proc)
	s.DesyncRunning = e.desync.Running()
	s.DesyncStrategy = e.desync.Strategy()
	s.WarpReady = e.warp != nil
	return s
}

func isDone(p *core.Process) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

func (e *Engine) setPhase(phase, msg string) {
	e.mu.Lock()
	e.st.Phase, e.st.Message = phase, msg
	e.mu.Unlock()
	if msg != "" {
		e.Log.Printf("%s: %s", phase, msg)
	}
	e.Changed()
}

// Sites returns the merged site list (shared list + the user's own).
func (e *Engine) Sites() []settings.Site {
	s := e.Store.Get()
	e.mu.Lock()
	remote := e.remote
	e.mu.Unlock()
	if !s.RemoteLists {
		remote = nil
	}
	return settings.MergeSites(remote, s.Sites, s.Removed)
}

// RemoteDomains is the set of domains that came from the shared list.
func (e *Engine) RemoteDomains() map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := map[string]bool{}
	for _, s := range e.remote {
		m[s.Domain] = true
	}
	return m
}

func (e *Engine) loadCachedRemote() []settings.Site {
	b, err := os.ReadFile(filepath.Join(e.P.Lists, "blocked.txt"))
	if err != nil {
		return nil
	}
	return settings.ParseList(string(b))
}

func (e *Engine) refreshRemote(ctx context.Context) {
	if !e.Store.Get().RemoteLists {
		return
	}
	txt, err := fetch.GetText(ctx, e.httpClient(30*time.Second), RemoteListURL)
	if err != nil && e.coreUp() {
		txt, err = fetch.GetText(ctx, fetch.Client(e.probe(), 30*time.Second), RemoteListURL)
	}
	if err != nil {
		e.Log.Printf("shared site list refresh failed: %v", err)
		return
	}
	sites := settings.ParseList(txt)
	_ = paths.WriteFileAtomic(filepath.Join(e.P.Lists, "blocked.txt"), []byte(txt), 0o600)
	e.mu.Lock()
	e.remote = sites
	e.lastRemote = time.Now()
	e.mu.Unlock()
	e.Log.Printf("shared site list: %d entries", len(sites))
}

func (e *Engine) httpClient(t time.Duration) *http.Client { return fetch.Client(0, t) }

func (e *Engine) probe() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.probePort
}

func (e *Engine) coreUp() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.proc != nil && !isDone(e.proc)
}

func (e *Engine) controller() *core.Controller {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ctrl
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func randomSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Apply (re)starts everything according to the current settings.
func (e *Engine) Apply(ctx context.Context) error {
	e.op.Lock()
	defer e.op.Unlock()
	return e.apply(ctx)
}

// ApplySoon restarts the engine shortly from now. Calls made in quick
// succession (removing several sites in a row) are merged into one restart,
// so the connection isn't cut for every click.
func (e *Engine) ApplySoon() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.soon != nil {
		e.soon.Stop()
	}
	e.soon = time.AfterFunc(400*time.Millisecond, func() { _ = e.Apply(context.Background()) })
}

// Retry clears any restart-loop pause and restarts everything now.
func (e *Engine) Retry(ctx context.Context) error {
	e.mu.Lock()
	e.holdUntil, e.applies = time.Time{}, nil
	e.mu.Unlock()
	e.op.Lock()
	defer e.op.Unlock()
	e.running = runState{} // force a real restart
	return e.apply(ctx)
}

// callers names the functions that led to apply, for the log.
func callers() string {
	pc := make([]uintptr, 8)
	n := runtime.Callers(3, pc)
	frames := runtime.CallersFrames(pc[:n])
	var out []string
	for {
		f, more := frames.Next()
		name := f.Function
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if !strings.HasPrefix(name, "runtime.") && !strings.HasPrefix(name, "net/http") && len(out) < 4 {
			out = append(out, name)
		}
		if !more {
			break
		}
	}
	return strings.Join(out, " < ")
}

// guardApply refuses to restart the engine over and over: six restarts in
// 30 seconds pause it for two minutes instead of cutting the connection in a
// loop.
func (e *Engine) guardApply() error {
	now := time.Now()
	e.mu.Lock()
	if now.Before(e.holdUntil) {
		e.mu.Unlock()
		return errors.New("the engine was restarting too often and is paused for a moment")
	}
	recent := e.applies[:0]
	for _, t := range e.applies {
		if now.Sub(t) < 30*time.Second {
			recent = append(recent, t)
		}
	}
	e.applies = append(recent, now)
	storm := len(e.applies) >= 6
	if storm {
		e.holdUntil = now.Add(2 * time.Minute)
		e.applies = nil
	}
	e.mu.Unlock()
	if storm {
		e.Log.Printf("restart loop detected (%s); pausing automatic restarts for 2 minutes", callers())
		e.setPhase(PhaseError, "The engine kept restarting, so it was paused. Open Logs, then press Retry.")
		return errors.New("restart loop")
	}
	return nil
}

func (e *Engine) apply(ctx context.Context) error {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return nil
	}
	// Only the site list changed? Swap the rules live: nothing reconnects.
	if e.hotApply(ctx) {
		return nil
	}
	if err := e.guardApply(); err != nil {
		return err
	}
	e.Log.Printf("applying settings (requested by %s)", callers())
	s := e.Store.Get()
	e.mu.Lock()
	e.st.Legacy = sysx.LegacyInstalled()
	e.st.Pending = nil
	e.st.Warnings = nil
	e.mu.Unlock()

	if s.Mode == settings.ModeOff {
		e.mu.Lock()
		e.wantRun = false
		e.mu.Unlock()
		e.stopAll()
		e.setPhase(PhaseStopped, "Protection is off")
		return nil
	}
	e.mu.Lock()
	e.wantRun = true
	e.mu.Unlock()

	// 1. Engine binary.
	ver := core.Version(e.P)
	if ver == "" {
		e.setPhase(PhaseInstalling, "Downloading the Mihomo engine…")
		tag, err := e.install(ctx, "Mihomo", func(c *http.Client) (string, error) {
			return core.Install(ctx, c, e.P, s.Trusted)
		})
		if err != nil {
			return e.fail(err)
		}
		ver = tag
	}
	e.mu.Lock()
	e.st.CoreVersion = ver
	e.mu.Unlock()

	// 2. WARP (best effort, direct first). After a failure, automatic
	// retries wait 30 minutes so every settings change stays fast.
	e.mu.Lock()
	warpCooling := time.Since(e.warpFailed) < 30*time.Minute
	e.mu.Unlock()
	tryWarp := s.WARP && e.warpProfile() == nil && !warpCooling
	if tryWarp {
		e.setPhase(PhaseStarting, "Registering Cloudflare WARP…")
		_ = e.registerWarp(ctx, 0)
	}

	// 3. Config.
	if err := e.startCore(ctx, s); err != nil {
		return e.fail(err)
	}
	if tryWarp && e.warpProfile() == nil {
		if err := e.registerWarp(ctx, e.probe()); err == nil {
			if err := e.startCore(ctx, s); err != nil {
				return e.fail(err)
			}
		} else {
			e.mu.Lock()
			e.warpFailed = time.Now()
			e.mu.Unlock()
		}
	}
	if s.WARP && e.warpProfile() == nil {
		if s.PublicNodes {
			e.warn("Cloudflare WARP is not reachable here, so public nodes are carrying blocked sites.")
		} else {
			e.warn("Cloudflare WARP is not reachable here. Turn on public nodes in Settings to unblock sites anyway.")
		}
	}

	// 4. Desync tier.
	if err := e.applyDesync(ctx, s); err != nil {
		e.warn("DPI desync: " + err.Error())
	}

	if (!s.PublicNodes || len(s.Providers) == 0) && e.warpProfile() == nil && !s.WARP {
		e.warn("No exit is available, so sites that need the tunnel will go direct.")
	}
	e.mu.Lock()
	e.restarts = 0
	e.nextRetry = time.Time{}
	e.failStreak = 0 // judge the new engine on its own health checks
	e.mu.Unlock()
	e.setPhase(PhaseRunning, "Protected")
	go e.checkHealth(context.Background())
	return nil
}

func (e *Engine) warn(msg string) {
	e.Log.Printf("warning: %s", msg)
	e.mu.Lock()
	e.st.Warnings = append(e.st.Warnings, msg)
	e.mu.Unlock()
}

func (e *Engine) fail(err error) error {
	var uv *fetch.UnverifiedError
	if errors.As(err, &uv) {
		e.mu.Lock()
		e.st.Pending = &Pending{Name: uv.Name, SHA256: uv.SHA256}
		e.mu.Unlock()
	}
	e.setPhase(PhaseError, err.Error())
	return err
}

// install runs an installer directly, then through the tunnel if that fails.
func (e *Engine) install(ctx context.Context, what string, fn func(*http.Client) (string, error)) (string, error) {
	tag, err := fn(e.httpClient(5 * time.Minute))
	var uv *fetch.UnverifiedError
	if err != nil && !errors.As(err, &uv) && e.coreUp() {
		e.Log.Printf("%s download failed directly (%v); retrying through the tunnel", what, err)
		tag, err = fn(fetch.Client(e.probe(), 5*time.Minute))
	}
	if err == nil {
		e.Log.Printf("%s %s installed and verified", what, tag)
	}
	return tag, err
}

func (e *Engine) warpProfile() *warp.Profile {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.warp
}

func (e *Engine) registerWarp(ctx context.Context, viaPort int) error {
	c := fetch.Client(viaPort, 30*time.Second)
	prof, err := warp.Register(ctx, c)
	if err != nil {
		e.Log.Printf("WARP registration failed: %v", err)
		return err
	}
	if err := warp.Save(e.P, prof); err != nil {
		return err
	}
	e.mu.Lock()
	e.warp = prof
	e.mu.Unlock()
	e.Log.Printf("WARP device registered (%s)", prof.IPv4)
	return nil
}

func (e *Engine) effective(s settings.Settings) (settings.Settings, []string) {
	var warns []string
	if s.TUN && !sysx.IsAdmin() {
		s.TUN = false
		warns = append(warns, "Whole-device mode needs administrator rights; running in browser-proxy mode")
	}
	if s.Desync && !desync.Available() {
		s.Desync = false
	}
	return s, warns
}

func (e *Engine) startCore(ctx context.Context, s settings.Settings) error {
	s, warns := e.effective(s)
	for _, w := range warns {
		e.warn(w)
	}
	ctrlPort, err := freePort()
	if err != nil {
		return err
	}
	probePort, err := freePort()
	if err != nil {
		return err
	}
	opts := e.options()
	opts.Secret, opts.ControllerPort, opts.ProbePort = randomSecret(), ctrlPort, probePort
	err = e.launch(ctx, s, opts)
	if err != nil {
		e.Log.Printf("the full config failed (%v); using compatibility mode", err)
		opts.Compat = true
		err = e.launch(ctx, s, opts)
		if err != nil && len(opts.Nodes) > 0 { // a bad server must not break everything
			opts.Nodes = nil
			if err = e.launch(ctx, s, opts); err == nil {
				e.warn("The engine refused one of your servers, so they are not in use. Remove the bad one in Settings → My servers.")
				return nil
			}
		}
		if err != nil {
			return err
		}
		e.warn("Running in compatibility mode: site changes reconnect the engine. Send the Logs to the developer.")
	}
	return nil
}

// launch writes, validates and starts one config.
func (e *Engine) launch(ctx context.Context, s settings.Settings, opts core.Options) error {
	var sets map[string]string
	if !opts.Compat {
		sets = core.RuleSets(s, opts)
		if err := e.writeSets(sets); err != nil {
			return err
		}
	}
	cfg, err := core.Build(s, opts)
	if err != nil {
		return err
	}
	tmp := e.P.Config + ".next"
	if err := paths.WriteFileAtomic(tmp, cfg, 0o600); err != nil {
		return err
	}
	if err := core.Test(e.P, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	e.stopCore()
	if err := os.Rename(tmp, e.P.Config); err != nil {
		return err
	}
	e.setPhase(PhaseStarting, "Starting the engine…")
	proc, err := core.Start(e.P, e.Log.Writer("mihomo"))
	if err != nil {
		return err
	}
	ctrl := &core.Controller{Base: fmt.Sprintf("http://127.0.0.1:%d", opts.ControllerPort), Secret: opts.Secret,
		HTTP: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}}}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := ctrl.Ready(rctx); err != nil {
		proc.Stop()
		return fmt.Errorf("engine did not start (port %d in use? check Logs): %w", s.MixedPort, err)
	}
	if !opts.Compat {
		if err := setsLoaded(rctx, ctrl); err != nil {
			proc.Stop()
			return err
		}
	}
	e.mu.Lock()
	e.proc, e.ctrl, e.probePort = proc, ctrl, opts.ProbePort
	e.st.TUNActive = s.TUN
	e.mu.Unlock()
	e.running = runState{}
	if !opts.Compat {
		e.running = runState{fingerprint: fingerprint(s, opts), sets: sets}
	}
	return nil
}

func (e *Engine) desyncDomains() []string {
	var d []string
	for _, st := range settings.Active(e.Sites()) {
		if st.Method == settings.MethodDesync {
			d = append(d, st.Domain)
		}
	}
	return d
}

func (e *Engine) ensureDesync(ctx context.Context) error {
	if desync.Installed(e.P) {
		return nil
	}
	s := e.Store.Get()
	_, err := e.install(ctx, "GoodbyeDPI", func(c *http.Client) (string, error) {
		return desync.Install(ctx, c, e.P, s.Trusted)
	})
	if err != nil {
		var uv *fetch.UnverifiedError
		if errors.As(err, &uv) {
			e.mu.Lock()
			e.st.Pending = &Pending{Name: uv.Name, SHA256: uv.SHA256}
			e.mu.Unlock()
		}
	}
	return err
}

func (e *Engine) applyDesync(ctx context.Context, s settings.Settings) error {
	domains := e.desyncDomains()
	if !s.Desync || !desync.Available() || len(domains) == 0 {
		e.desync.Stop()
		return nil
	}
	if err := e.ensureDesync(ctx); err != nil {
		return err
	}
	if err := desync.WriteHosts(e.P, domains); err != nil {
		return err
	}
	return e.desync.Start(s.DesyncStrategy, true)
}

func (e *Engine) stopCore() {
	e.mu.Lock()
	p := e.proc
	e.proc, e.ctrl = nil, nil
	e.mu.Unlock()
	p.Stop()
}

func (e *Engine) stopAll() {
	e.desync.Stop()
	e.stopCore()
	e.mu.Lock()
	e.st.Route, e.st.Exit, e.st.ExitDelay = nil, "", 0
	e.mu.Unlock()
}

// Shutdown stops everything for app exit.
func (e *Engine) Shutdown() {
	e.op.Lock()
	defer e.op.Unlock()
	e.mu.Lock()
	e.wantRun = false
	e.mu.Unlock()
	e.stopAll()
}

// Close shuts down for good: no scheduled apply runs afterwards and the log
// file is released (Windows can't delete an open file).
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	if e.soon != nil {
		e.soon.Stop()
	}
	e.mu.Unlock()
	e.Shutdown()
	e.Log.Close()
}

// Run starts the engine and the background loops until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	_ = e.Apply(ctx)
	go e.refreshRemoteThenReapply(ctx)
	tick := time.NewTicker(15 * time.Second) // fewer wakeups; the watchdog is local and cheap
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n++
		e.watchdog(ctx)
		if n%20 == 0 && !sysx.OnBattery() { // every 5 minutes, skipped on battery
			e.checkHealth(ctx)
		}
		e.mu.Lock()
		remoteDue := time.Since(e.lastRemote) > 12*time.Hour
		updDue := time.Since(e.lastUpdChk) > 24*time.Hour
		e.mu.Unlock()
		if remoteDue && n%20 == 0 && !sysx.OnBattery() {
			go e.refreshRemoteThenReapply(ctx)
		}
		if updDue && n%4 == 0 && e.Store.Get().CheckUpdates {
			go e.CheckUpdate(ctx, true)
		}
	}
}

func (e *Engine) refreshRemoteThenReapply(ctx context.Context) {
	before := fmt.Sprint(e.Sites())
	e.refreshRemote(ctx)
	if fmt.Sprint(e.Sites()) != before && e.Store.Get().Mode != settings.ModeOff {
		e.Log.Printf("site list changed; reloading")
		_ = e.Apply(ctx)
	}
}

// watchdog restarts a crashed engine or desync process, backing off
// exponentially (5s, 10s, 20s … capped at 10 min) while it keeps failing.
func (e *Engine) watchdog(ctx context.Context) {
	if !e.op.TryLock() {
		return // an apply/diagnose is in progress
	}
	defer e.op.Unlock()
	e.mu.Lock()
	want, proc, next, pending := e.wantRun, e.proc, e.nextRetry, e.st.Pending != nil
	e.mu.Unlock()
	if !want || pending {
		return // a download is waiting for the user's confirmation
	}
	s := e.Store.Get()
	if proc == nil || isDone(proc) {
		if time.Now().Before(next) {
			return
		}
		e.mu.Lock()
		e.restarts++
		n := e.restarts
		wait := 5 * time.Second << min(n, 7)
		if wait > 10*time.Minute {
			wait = 10 * time.Minute
		}
		e.nextRetry = time.Now().Add(wait)
		e.mu.Unlock()
		e.Log.Printf("engine is not running; self-healing (attempt %d)", n)
		if n == 1 {
			e.Notify("LiberationDPI", "Engine stopped unexpectedly. Recovering…", true)
		}
		if err := e.apply(ctx); err != nil {
			e.Log.Printf("recovery failed: %v (next try in %s)", err, wait)
		}
		return
	}
	if s.Desync && desync.Available() && len(e.desyncDomains()) > 0 && desync.Installed(e.P) && !e.desync.Running() {
		e.Log.Printf("GoodbyeDPI stopped; restarting it")
		if err := e.applyDesync(ctx, s); err != nil {
			e.Log.Printf("desync restart failed: %v", err)
		}
	}
}

// checkHealth resolves the active route, detects WARP→community fallback
// and refreshes node sources when no exit works.
func (e *Engine) checkHealth(ctx context.Context) {
	ctrl := e.controller()
	if ctrl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	px, err := ctrl.Proxies(ctx)
	if err != nil {
		return
	}
	route := []string{}
	cur := core.GroupExit
	for i := 0; i < 6; i++ {
		p, ok := px[cur]
		if !ok || p.Now == "" {
			break
		}
		route = append(route, p.Now)
		cur = p.Now
	}
	last := ""
	if len(route) > 0 {
		last = route[len(route)-1]
	}
	own := false
	for _, n := range e.Nodes.List() {
		own = own || n.Name == last
	}
	onCommunity := last != "" && !own && !strings.HasPrefix(last, "WARP") && last != "DIRECT"
	nodes := 0
	if cnt, err := ctrl.ProviderCount(ctx); err == nil {
		for _, n := range cnt {
			nodes += n
		}
	}
	delay := px[last].LastDelay()
	e.mu.Lock()
	e.st.Route, e.st.Exit, e.st.ExitDelay, e.st.OnCommunity, e.st.Nodes = route, px[core.GroupExit].Now, delay, onCommunity, nodes
	kind := ""
	switch {
	case strings.HasPrefix(last, "WARP"):
		kind = "warp"
	case onCommunity:
		kind = "public"
	}
	prevKind := e.exitKind
	if kind != "" {
		e.exitKind = kind
	}
	e.mu.Unlock()
	// Tell the user whenever blocked sites move between WARP and public nodes.
	if kind != "" && prevKind != "" && kind != prevKind && e.Store.Get().NotifyFallback {
		if kind == "public" {
			e.Notify("Switched to public nodes", "Cloudflare WARP isn't answering, so blocked sites now use volunteer servers. Avoid signing in to banking or email.", true)
		} else {
			e.Notify("Back on Cloudflare WARP", "Blocked sites are using Cloudflare WARP again.", false)
		}
	}

	res, err := ctrl.GroupDelay(ctx, core.GroupSmart, 6000)
	healthy := err == nil && anyPositive(res)
	e.mu.Lock()
	if healthy {
		e.failStreak = 0
	} else {
		e.failStreak++
	}
	streak := e.failStreak
	phase := e.st.Phase
	e.mu.Unlock()
	switch {
	case healthy && phase == PhaseDegraded:
		e.setPhase(PhaseRunning, "Protected")
	case !healthy && streak >= 3 && phase == PhaseRunning:
		msg := "No exit is answering right now."
		if !e.Store.Get().PublicNodes {
			msg = "WARP isn't answering. Allow public nodes in Settings to keep blocked sites working."
		}
		e.setPhase(PhaseDegraded, msg)
		e.Notify("LiberationDPI", msg, true)
		for _, p := range e.Store.Get().Providers {
			if p.Enabled && e.Store.Get().PublicNodes {
				k := settings.ProviderKey(p.Name)
				_ = ctrl.RefreshProvider(ctx, k)
				_ = ctrl.HealthcheckProvider(ctx, k)
			}
		}
	}
	e.Changed()
}

func anyPositive(m map[string]int) bool {
	for _, v := range m {
		if v > 0 {
			return true
		}
	}
	return false
}

// TrustAsset records the user's acceptance of an unverified download and
// retries.
func (e *Engine) TrustAsset(ctx context.Context, name, sha string) error {
	_, err := e.Store.Update(func(s *settings.Settings) error {
		s.Trusted[name] = strings.ToLower(sha)
		return nil
	})
	if err != nil {
		return err
	}
	return e.Retry(ctx) // a full restart, so the trusted file gets installed
}

// --- update ---

// CheckUpdate looks for a newer release; notify shows a toast if found.
func (e *Engine) CheckUpdate(ctx context.Context, notify bool) (*update.Info, error) {
	info, err := update.Check(ctx, e.httpClient(30*time.Second), e.Version)
	e.mu.Lock()
	e.lastUpdChk = time.Now()
	if err == nil {
		e.upd = info
	}
	notice := e.updNotice
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if notify && info.Available && notice != info.Latest {
		e.mu.Lock()
		e.updNotice = info.Latest
		e.mu.Unlock()
		e.Notify("Update available", "LiberationDPI "+info.Latest+" is ready. Open the app to install it.", false)
	}
	return info, nil
}

// UpdateInfo returns the last check result.
func (e *Engine) UpdateInfo() *update.Info {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.upd
}

// ApplyUpdate installs the update; the caller must exit afterwards.
func (e *Engine) ApplyUpdate(ctx context.Context) error {
	info := e.UpdateInfo()
	if info == nil {
		var err error
		if info, err = e.CheckUpdate(ctx, false); err != nil {
			return err
		}
	}
	return update.Apply(ctx, e.httpClient(5*time.Minute), info)
}

// UpdateEngine re-downloads the latest Mihomo.
func (e *Engine) UpdateEngine(ctx context.Context) (string, error) {
	e.op.Lock()
	defer e.op.Unlock()
	s := e.Store.Get()
	rel, err := fetch.Latest(ctx, e.httpClient(30*time.Second), core.Repo)
	if err != nil {
		return "", err
	}
	cur := core.Version(e.P)
	if cur != "" && fetch.CompareVersions(cur, rel.Tag) >= 0 {
		return cur, nil
	}
	e.stopCore() // the exe is locked while running
	tag, err := e.install(ctx, "Mihomo", func(c *http.Client) (string, error) {
		return core.Install(ctx, c, e.P, s.Trusted)
	})
	if err != nil {
		_ = e.apply(ctx)
		return "", err
	}
	return tag, e.apply(ctx)
}
