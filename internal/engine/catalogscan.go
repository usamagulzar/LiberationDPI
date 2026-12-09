package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/settings"
)

const (
	maxScan   = 800
	scanChunk = 16
)

// ScanStatus is the progress of a catalog scan, polled by the UI.
type ScanStatus struct {
	Running bool            `json:"running"`
	Total   int             `json:"total"`
	Done    int             `json:"done"`
	Added   int             `json:"added"`
	Current string          `json:"current,omitempty"`
	Results []RelatedResult `json:"results"`
	Covered []string        `json:"covered,omitempty"` // already in the list, skipped
	Error   string          `json:"error,omitempty"`
}

type scanState struct {
	mu     sync.Mutex
	st     ScanStatus
	cancel context.CancelFunc
}

// StartScan tests the given domains on this connection in the background and
// (if add is true) adds the blocked ones. Poll ScanStatus for progress.
func (e *Engine) StartScan(domains []string, add bool) error {
	var list []string
	seen := map[string]bool{}
	for _, d := range domains {
		n, err := settings.NormalizeDomain(d)
		if err != nil || seen[n] {
			continue
		}
		seen[n] = true
		list = append(list, n)
	}
	if len(list) == 0 {
		return errors.New("no valid domains selected")
	}
	if len(list) > maxScan {
		return errors.New("too many at once; select up to 800 sites")
	}
	e.scan.mu.Lock()
	if e.scan.st.Running {
		e.scan.mu.Unlock()
		return errors.New("a scan is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.scan.cancel = cancel
	e.scan.st = ScanStatus{Running: true, Total: len(list), Results: []RelatedResult{}}
	e.scan.mu.Unlock()
	go e.runScan(ctx, list, add)
	return nil
}

func (e *Engine) runScan(ctx context.Context, list []string, add bool) {
	defer func() {
		e.scan.mu.Lock()
		e.scan.st.Running, e.scan.st.Current = false, ""
		if ctx.Err() != nil && e.scan.st.Error == "" {
			e.scan.st.Error = "stopped"
		}
		added := e.scan.st.Added
		e.scan.mu.Unlock()
		if added > 0 {
			_ = e.Apply(context.Background())
		}
	}()
	for i := 0; i < len(list) && ctx.Err() == nil; i += scanChunk {
		end := i + scanChunk
		if end > len(list) {
			end = len(list)
		}
		chunk := list[i:end]
		e.scan.mu.Lock()
		e.scan.st.Current = chunk[0]
		e.scan.mu.Unlock()

		e.op.Lock()
		s := e.Store.Get()
		covered := map[string]bool{}
		for _, d := range chunk {
			if settings.Covers(e.Sites(), d) {
				covered[d] = true
			}
		}
		res := e.discoverLocked(ctx, chunk, add, s.DesyncStrategy, "")
		e.restoreDesync()
		e.op.Unlock()

		e.scan.mu.Lock()
		e.scan.st.Results = append(e.scan.st.Results, res...)
		for _, d := range chunk {
			if covered[d] {
				e.scan.st.Covered = append(e.scan.st.Covered, d)
			}
		}
		e.scan.st.Added += countAdded(res)
		e.scan.st.Done += len(chunk)
		e.scan.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
}

// StartRetest re-tests sites already in the list in the background: each is
// classified again (open / desync / tunnel / unreachable) and, for main sites,
// the domains they depend on are scanned and filed under them.
func (e *Engine) StartRetest(domains []string, all bool) error {
	have := map[string]settings.Site{}
	var every []string
	for _, st := range e.Sites() {
		have[st.Domain] = st
		every = append(every, st.Domain)
	}
	var list []string
	if all {
		list = every
	} else {
		seen := map[string]bool{}
		for _, d := range domains {
			if n, err := settings.NormalizeDomain(d); err == nil && !seen[n] {
				if _, ok := have[n]; ok {
					seen[n] = true
					list = append(list, n)
				}
			}
		}
	}
	if len(list) == 0 {
		return errors.New("no sites to scan")
	}
	e.scan.mu.Lock()
	if e.scan.st.Running {
		e.scan.mu.Unlock()
		return errors.New("a scan is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.scan.cancel = cancel
	e.scan.st = ScanStatus{Running: true, Total: len(list), Results: []RelatedResult{}}
	e.scan.mu.Unlock()
	go e.runRetest(ctx, list)
	return nil
}

func (e *Engine) runRetest(ctx context.Context, list []string) {
	defer func() {
		e.scan.mu.Lock()
		e.scan.st.Running, e.scan.st.Current = false, ""
		if ctx.Err() != nil && e.scan.st.Error == "" {
			e.scan.st.Error = "stopped"
		}
		e.scan.mu.Unlock()
		_ = e.Apply(context.Background())
	}()
	const chunkSize = 8
	for i := 0; i < len(list) && ctx.Err() == nil; i += chunkSize {
		end := i + chunkSize
		if end > len(list) {
			end = len(list)
		}
		chunk := list[i:end]
		e.scan.mu.Lock()
		e.scan.st.Current = chunk[0]
		e.scan.mu.Unlock()

		e.op.Lock()
		s := e.Store.Get()
		verdict := e.classifyLocked(ctx, chunk, s.DesyncStrategy)
		known := map[string]settings.Site{}
		for _, st := range e.Sites() {
			known[st.Domain] = st
		}
		_, _ = e.Store.Update(func(st *settings.Settings) error {
			for _, d := range chunk {
				old := known[d]
				n := settings.Site{Domain: d, Method: old.Method, Parent: old.Parent, Status: verdict[d], Hidden: old.Hidden}
				if v := verdict[d]; v == "desync" || v == "tunnel" {
					n.Method = v
				}
				var keep []settings.Site
				for _, x := range st.Sites {
					if x.Domain != d {
						keep = append(keep, x)
					}
				}
				st.Sites = append(keep, n)
				st.Removed = without(st.Removed, d)
			}
			return nil
		})
		var results []RelatedResult
		for _, d := range chunk {
			results = append(results, RelatedResult{Host: d, Domain: d, Verdict: verdict[d]})
		}
		// Main sites: look for the domains they depend on.
		for _, d := range chunk {
			if ctx.Err() != nil {
				break
			}
			if known[d].Parent != "" || verdict[d] == "unreachable" {
				continue
			}
			e.desync.Stop()
			if hosts := e.scanHosts(ctx, d, s.DesyncStrategy); len(hosts) > 0 {
				results = append(results, e.discoverLocked(ctx, hosts, true, s.DesyncStrategy, d)...)
			}
		}
		e.restoreDesync()
		e.op.Unlock()

		e.scan.mu.Lock()
		e.scan.st.Results = append(e.scan.st.Results, results...)
		e.scan.st.Added += countAdded(results)
		e.scan.st.Done += len(chunk)
		e.scan.mu.Unlock()
	}
}

// ScanStatus returns a snapshot of the current or last scan.
func (e *Engine) ScanStatus() ScanStatus {
	e.scan.mu.Lock()
	defer e.scan.mu.Unlock()
	st := e.scan.st
	st.Results = append([]RelatedResult(nil), st.Results...)
	st.Covered = append([]string(nil), st.Covered...)
	return st
}

// CancelScan stops a running scan after the current batch.
func (e *Engine) CancelScan() {
	e.scan.mu.Lock()
	if e.scan.cancel != nil {
		e.scan.cancel()
	}
	e.scan.mu.Unlock()
}
