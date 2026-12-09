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
		res := e.discoverLocked(ctx, chunk, add, s.DesyncStrategy)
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
