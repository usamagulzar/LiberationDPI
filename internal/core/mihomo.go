package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/fetch"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
)

// Repo is the upstream Mihomo repository.
const Repo = "MetaCubeX/mihomo"

// assetPatterns picks the right Mihomo build for this machine. On amd64 the
// "compatible" build (no AVX2 requirement) is preferred.
func assetPatterns() []string {
	ext := `gz`
	if runtime.GOOS == "windows" {
		ext = `zip`
	}
	base := `^mihomo-` + runtime.GOOS + `-` + runtime.GOARCH
	if runtime.GOARCH == "amd64" {
		return []string{base + `-compatible-v[0-9.]+\.` + ext + `$`, base + `-v[0-9.]+\.` + ext + `$`}
	}
	return []string{base + `-v[0-9.]+\.` + ext + `$`}
}

// Install downloads and verifies the latest Mihomo into p.CoreBin.
func Install(ctx context.Context, c *http.Client, p paths.Paths, trusted map[string]string) (string, error) {
	rel, err := fetch.Latest(ctx, c, Repo)
	if err != nil {
		return "", err
	}
	a, ok := rel.Pick(assetPatterns()...)
	if !ok {
		return "", fmt.Errorf("no Mihomo build for %s/%s in %s", runtime.GOOS, runtime.GOARCH, rel.Tag)
	}
	archive := filepath.Join(p.Core, a.Name)
	if _, err := fetch.Download(ctx, c, a, archive, trusted); err != nil {
		return "", err
	}
	defer os.Remove(archive)
	newBin := p.CoreBin + ".new"
	if strings.HasSuffix(a.Name, ".zip") {
		n, err := fetch.ExtractZip(archive, p.Core, func(name string) string {
			if strings.HasSuffix(strings.ToLower(name), ".exe") {
				return filepath.Base(newBin)
			}
			return ""
		})
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", errors.New("no executable inside the Mihomo archive")
		}
	} else if err := fetch.Gunzip(archive, newBin); err != nil {
		return "", err
	}
	if err := os.Chmod(newBin, 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(newBin, p.CoreBin); err != nil {
		return "", err
	}
	return rel.Tag, nil
}

var versionRe = regexp.MustCompile(`v\d+\.\d+\.\d+`)

// Version returns the installed Mihomo version ("" if not installed).
func Version(p paths.Paths) string {
	if _, err := os.Stat(p.CoreBin); err != nil {
		return ""
	}
	cmd := exec.Command(p.CoreBin, "-v")
	sysx.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return versionRe.FindString(string(out))
}

// Test asks Mihomo to validate a config file without running it.
func Test(p paths.Paths, cfgPath string) error {
	cmd := exec.Command(p.CoreBin, "-t", "-d", p.Core, "-f", cfgPath)
	sysx.HideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return fmt.Errorf("config rejected by Mihomo: %s", msg)
	}
	return nil
}

// Process supervises one running Mihomo instance.
type Process struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	done    chan struct{}
	exitErr error
}

// Start launches Mihomo. logw receives its output.
func Start(p paths.Paths, logw io.Writer) (*Process, error) {
	cmd := exec.Command(p.CoreBin, "-d", p.Core, "-f", p.Config)
	cmd.Dir = p.Core
	cmd.Stdout = logw
	cmd.Stderr = logw
	sysx.HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pr := &Process{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		pr.mu.Lock()
		pr.exitErr = err
		pr.mu.Unlock()
		close(pr.done)
	}()
	return pr, nil
}

// Done is closed when the process exits.
func (pr *Process) Done() <-chan struct{} { return pr.done }

// Stop kills the process and waits for it.
func (pr *Process) Stop() {
	if pr == nil {
		return
	}
	select {
	case <-pr.done:
		return
	default:
	}
	_ = pr.cmd.Process.Kill()
	select {
	case <-pr.done:
	case <-time.After(5 * time.Second):
	}
}

// Controller talks to Mihomo's REST API.
type Controller struct {
	Base   string
	Secret string
	HTTP   *http.Client
}

func (c *Controller) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("controller %s %s: HTTP %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Ready waits until the controller answers.
func (c *Controller) Ready(ctx context.Context) error {
	for {
		if err := c.do(ctx, http.MethodGet, "/version", nil, nil); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// ProxyInfo is one entry of /proxies.
type ProxyInfo struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Now     string   `json:"now,omitempty"`
	All     []string `json:"all,omitempty"`
	Alive   bool     `json:"alive"`
	History []struct {
		Delay int `json:"delay"`
	} `json:"history"`
}

// LastDelay is the most recent measured delay (0 = unknown/failed).
func (p ProxyInfo) LastDelay() int {
	if len(p.History) == 0 {
		return 0
	}
	return p.History[len(p.History)-1].Delay
}

// Proxies returns every proxy and group.
func (c *Controller) Proxies(ctx context.Context) (map[string]ProxyInfo, error) {
	var out struct {
		Proxies map[string]ProxyInfo `json:"proxies"`
	}
	err := c.do(ctx, http.MethodGet, "/proxies", nil, &out)
	return out.Proxies, err
}

// Select pins a member of a select group.
func (c *Controller) Select(ctx context.Context, group, name string) error {
	return c.do(ctx, http.MethodPut, "/proxies/"+url.PathEscape(group), map[string]string{"name": name}, nil)
}

// GroupDelay health-checks every member of a group, returning name→ms.
func (c *Controller) GroupDelay(ctx context.Context, group string, timeoutMs int) (map[string]int, error) {
	q := url.Values{"url": {healthURL}, "timeout": {fmt.Sprint(timeoutMs)}}
	out := map[string]int{}
	err := c.do(ctx, http.MethodGet, "/group/"+url.PathEscape(group)+"/delay?"+q.Encode(), nil, &out)
	return out, err
}

// RefreshProvider re-downloads a subscription.
func (c *Controller) RefreshProvider(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPut, "/providers/proxies/"+url.PathEscape(name), nil, nil)
}

// HealthcheckProvider re-tests a subscription's nodes.
func (c *Controller) HealthcheckProvider(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodGet, "/providers/proxies/"+url.PathEscape(name)+"/healthcheck", nil, nil)
}

// ProviderCount returns how many nodes each provider currently has.
func (c *Controller) ProviderCount(ctx context.Context) (map[string]int, error) {
	var out struct {
		Providers map[string]struct {
			Proxies     []json.RawMessage `json:"proxies"`
			VehicleType string            `json:"vehicleType"`
		} `json:"providers"`
	}
	if err := c.do(ctx, http.MethodGet, "/providers/proxies", nil, &out); err != nil {
		return nil, err
	}
	m := map[string]int{}
	for k, v := range out.Providers {
		if v.VehicleType == "HTTP" {
			m[k] = len(v.Proxies)
		}
	}
	return m, nil
}

// Conn is the part of a live connection we care about.
type Conn struct {
	ID      string
	Host    string
	Process string
	Rule    string
}

// Connections lists the engine's current connections.
func (c *Controller) Connections(ctx context.Context) ([]Conn, error) {
	var out struct {
		Connections []struct {
			ID       string `json:"id"`
			Metadata struct {
				Host        string `json:"host"`
				SniffHost   string `json:"sniffHost"`
				Process     string `json:"process"`
				ProcessPath string `json:"processPath"`
			} `json:"metadata"`
			Rule string `json:"rule"`
		} `json:"connections"`
	}
	if err := c.do(ctx, http.MethodGet, "/connections", nil, &out); err != nil {
		return nil, err
	}
	var res []Conn
	for _, x := range out.Connections {
		h := x.Metadata.Host
		if h == "" {
			h = x.Metadata.SniffHost
		}
		proc := x.Metadata.Process
		if proc == "" && x.Metadata.ProcessPath != "" {
			proc = filepath.Base(strings.ReplaceAll(x.Metadata.ProcessPath, "\\", "/"))
		}
		res = append(res, Conn{ID: x.ID, Host: strings.ToLower(h), Process: proc, Rule: x.Rule})
	}
	return res, nil
}

// CloseConnection drops one live connection so it reconnects under the new rules.
func (c *Controller) CloseConnection(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/connections/"+url.PathEscape(id), nil, nil)
}

// UpdateRuleSet re-reads one rule file.
func (c *Controller) UpdateRuleSet(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPut, "/providers/rules/"+url.PathEscape(name), nil, nil)
}

// RuleSetCounts returns how many rules each loaded set holds.
func (c *Controller) RuleSetCounts(ctx context.Context) (map[string]int, error) {
	var out struct {
		Providers map[string]struct {
			RuleCount int `json:"ruleCount"`
		} `json:"providers"`
	}
	if err := c.do(ctx, http.MethodGet, "/providers/rules", nil, &out); err != nil {
		return nil, err
	}
	m := map[string]int{}
	for k, v := range out.Providers {
		m[k] = v.RuleCount
	}
	return m, nil
}
