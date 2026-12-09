// Package desync runs GoodbyeDPI: it reshapes this machine's own TLS/HTTP
// packets (split ClientHello, fake packets, wrong checksums) so the ISP's DPI
// cannot read the site name. No third-party server is involved.
package desync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/fetch"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
)

// Repo is the upstream GoodbyeDPI repository.
const Repo = "ValdikSS/GoodbyeDPI"

// Strategy is one GoodbyeDPI parameter set.
type Strategy struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Args  []string `json:"-"`
}

// Strategies are tried in this order by auto-tune.
var Strategies = []Strategy{
	{"modern", "Modern (-9): fake packets + reverse fragmentation", []string{"-9"}},
	{"fakes", "Modern + extra fakes", []string{"-9", "--fake-gen=5", "--fake-resend=2"}},
	{"frag", "Fragment only (no fakes)", []string{"-e", "1", "--native-frag", "--reverse-frag", "-q"}},
	{"wrongseq", "Wrong-sequence fakes", []string{"-e", "2", "--native-frag", "--wrong-seq", "-q"}},
	{"legacy7", "Legacy -7", []string{"-7"}},
	{"legacy5", "Legacy -5", []string{"-5"}},
}

// Find returns a strategy by id (defaults to the first).
func Find(id string) Strategy {
	for _, s := range Strategies {
		if s.ID == id {
			return s
		}
	}
	return Strategies[0]
}

// Available reports whether desync can run on this machine. GoodbyeDPI's
// WinDivert driver exists for x86/x64 Windows only.
func Available() bool {
	return sysx.Supported && runtime.GOARCH == "amd64"
}

// Installed reports whether the binaries are present.
func Installed(p paths.Paths) bool {
	for _, f := range []string{"goodbyedpi.exe", "WinDivert.dll", "WinDivert64.sys"} {
		if _, err := os.Stat(filepath.Join(p.Desync, f)); err != nil {
			return false
		}
	}
	return true
}

// Install downloads and verifies GoodbyeDPI.
func Install(ctx context.Context, c *http.Client, p paths.Paths, trusted map[string]string) (string, error) {
	if !Available() {
		return "", errors.New("DPI desync needs Windows on x64")
	}
	rel, err := fetch.Latest(ctx, c, Repo)
	if err != nil {
		return "", err
	}
	a, ok := rel.Pick(`^goodbyedpi-[0-9][^/]*\.zip$`)
	if !ok {
		return "", fmt.Errorf("no GoodbyeDPI zip in release %s", rel.Tag)
	}
	archive := filepath.Join(p.Desync, a.Name)
	if _, err := fetch.Download(ctx, c, a, archive, trusted); err != nil {
		return "", err
	}
	defer os.Remove(archive)
	want := map[string]bool{"goodbyedpi.exe": true, "windivert.dll": true, "windivert64.sys": true}
	canon := map[string]string{"goodbyedpi.exe": "goodbyedpi.exe", "windivert.dll": "WinDivert.dll", "windivert64.sys": "WinDivert64.sys"}
	n, err := fetch.ExtractZip(archive, p.Desync, func(name string) string {
		parts := strings.Split(name, "/")
		base := strings.ToLower(parts[len(parts)-1])
		if len(parts) >= 2 && strings.EqualFold(parts[len(parts)-2], "x86_64") && want[base] {
			return canon[base]
		}
		return ""
	})
	if err != nil {
		return "", err
	}
	if n < 3 {
		return "", errors.New("GoodbyeDPI archive is missing x86_64 files")
	}
	return rel.Tag, nil
}

// WriteHosts writes the domain list GoodbyeDPI limits itself to.
func WriteHosts(p paths.Paths, domains []string) error {
	return paths.WriteFileAtomic(p.Blacklist, []byte(strings.Join(domains, "\n")+"\n"), 0o600)
}

// Runner supervises the GoodbyeDPI process.
type Runner struct {
	mu       sync.Mutex
	p        paths.Paths
	log      io.Writer
	cmd      *exec.Cmd
	done     chan struct{}
	strategy string
}

// NewRunner creates a stopped runner.
func NewRunner(p paths.Paths, log io.Writer) *Runner { return &Runner{p: p, log: log} }

// Start (re)launches GoodbyeDPI with a strategy. If hostsOnly is true it only
// touches the domains in the hosts file; otherwise it applies to all traffic
// (used while auto-tuning). It fails if the process exits within 1.5s, which
// is how bad flags or a missing driver show up.
func (r *Runner) Start(strategyID string, hostsOnly bool) error {
	r.Stop()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Find(strategyID)
	args := append([]string{}, st.Args...)
	if hostsOnly {
		args = append(args, "--blacklist", r.p.Blacklist)
	}
	cmd := exec.Command(r.p.DesyncBin, args...)
	cmd.Dir = r.p.Desync
	cmd.Stdout = r.log
	cmd.Stderr = r.log
	sysx.HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
		return fmt.Errorf("GoodbyeDPI exited immediately with strategy %q (exit %v)", st.ID, cmd.ProcessState)
	case <-time.After(1500 * time.Millisecond):
	}
	r.cmd, r.done, r.strategy = cmd, done, st.ID
	return nil
}

// Stop kills GoodbyeDPI if it is running.
func (r *Runner) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil {
		return
	}
	_ = r.cmd.Process.Kill()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
	r.cmd, r.done = nil, nil
}

// Running reports whether GoodbyeDPI is alive.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// Strategy returns the active strategy id.
func (r *Runner) Strategy() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.strategy
}
