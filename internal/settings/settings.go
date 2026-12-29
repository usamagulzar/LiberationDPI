// Package settings holds the user's configuration and validates every value
// that ends up inside the generated Mihomo config.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/usamagulzar/liberationdpi/internal/paths"
)

// Modes.
const (
	ModeSmart  = "smart"  // only listed sites are unblocked; everything else is direct
	ModeGlobal = "global" // everything goes through the exit
	ModeOff    = "off"    // engine stopped
)

// Site methods, in escalation order.
const (
	MethodDesync = "desync" // direct connection, packets reshaped by GoodbyeDPI (no third party)
	MethodTunnel = "tunnel" // routed through WARP, then community nodes
	MethodOff    = "off"    // listed but left alone: direct, no help (also beats a parent's rule)
)

// Provider is a community proxy subscription.
type Provider struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
	Desc    string `json:"desc,omitempty"`
}

// Site is a blocked domain and how to unblock it.
type Site struct {
	Domain string `json:"domain"`
	Method string `json:"method"`
	// Parent is the main site this one was found under (shown as a tree).
	Parent string `json:"parent,omitempty"`
	// Status is the last test result: open | desync | tunnel | unreachable.
	// Sites that are "open" need no help and are left out of the routing rules.
	Status string `json:"status,omitempty"`
	// Hidden keeps a site off the Sites page (Settings lists hidden sites).
	Hidden bool `json:"hidden,omitempty"`
}

// Settings is persisted as settings.json.
type Settings struct {
	Mode           string     `json:"mode"`
	TUN            bool       `json:"tun"`
	Desync         bool       `json:"desync"`
	DesyncStrategy string     `json:"desyncStrategy"`
	WARP           bool       `json:"warp"`
	PublicNodes    bool       `json:"publicNodes"` // allow volunteer community nodes as a last resort
	StrictNodes    bool       `json:"strictNodes"` // volunteer nodes must present a valid certificate
	BlockAds       bool       `json:"blockAds"`
	RemoteLists    bool       `json:"remoteLists"`
	MixedPort      int        `json:"mixedPort"`
	ExcludeRegions string     `json:"excludeRegions"`
	Providers      []Provider `json:"providers"`
	Sites          []Site     `json:"sites"`
	Autostart      bool       `json:"autostart"`
	CheckUpdates   bool       `json:"checkUpdates"`
	NotifyFallback bool       `json:"notifyFallback"`
	// Trusted maps an asset name to the SHA-256 the user accepted for a
	// download that GitHub publishes no checksum for.
	Trusted map[string]string `json:"trusted,omitempty"`
	// Removed remembers remote-list domains the user deleted locally.
	Removed []string `json:"removed,omitempty"`
}

// DefaultProviders are the community feeds (NoMoreWalls and Zhuhai were confirmed updated the day before this list was edited; the rest are best-effort).
func DefaultProviders() []Provider {
	return []Provider{
		{Name: "NoMoreWalls", URL: "https://raw.githubusercontent.com/peasoft/NoMoreWalls/master/list.yml", Enabled: true, Desc: "Pre-filtered, ~90 nodes, updated hourly. Best speed/size ratio."},
		{Name: "Ermaozi", URL: "https://raw.githubusercontent.com/ermaozi/get_subscribe/main/subscribe/clash.yml", Enabled: true, Desc: "~165 nodes incl. hysteria2/vless/trojan. Updated daily."},
		{Name: "Zhuhai Free Nodes", URL: "https://raw.githubusercontent.com/zhuhaiuk/free-nodes/main/clash_config.yaml", Enabled: true, Desc: "~30 http/socks5/vless/anytls nodes, refreshed hourly. Small and fast to test."},
		{Name: "TS-SF Fly", URL: "https://raw.githubusercontent.com/ts-sf/fly/main/clash", Enabled: true, Desc: "~200 vmess nodes, speed-tested at build time. Updated daily."},
		{Name: "Au1rxx Verified", URL: "https://raw.githubusercontent.com/Au1rxx/free-vpn-subscriptions/main/output/clash.yaml", Enabled: false, Desc: "~170+ nodes, TCP-checked hourly. Large file; some entries are malformed and skipped."},
		{Name: "Ruk1ng001", URL: "https://raw.githubusercontent.com/Ruk1ng001/freeSub/main/clash.yaml", Enabled: false, Desc: "Small (~15 usable nodes). Failover only."},
		{Name: "Anaer", URL: "https://raw.githubusercontent.com/anaer/Sub/main/clash.yaml", Enabled: false, Desc: "~1,800 nodes. Large pool, slower health checks."},
		{Name: "V2RayAggregator", URL: "https://raw.githubusercontent.com/mahdibland/V2RayAggregator/master/sub/sub_merge_yaml.yml", Enabled: false, Desc: "~4,000 nodes (1 MB). Heavy; last resort."},
	}
}

// Default returns first-run settings.
func Default() Settings {
	return Settings{
		Mode:           ModeSmart,
		TUN:            true,
		Desync:         true,
		DesyncStrategy: "modern",
		WARP:           true,
		BlockAds:       false,
		RemoteLists:    true,
		StrictNodes:    true,
		MixedPort:      40000,
		ExcludeRegions: `🇨🇳|中国|china`,
		Providers:      DefaultProviders(),
		Autostart:      true,
		CheckUpdates:   true,
		NotifyFallback: true,
		Trusted:        map[string]string{},
	}
}

var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// NormalizeDomain turns "https://www.X.com/path", "*.x.com" or "+.x.com" into
// "www.x.com" / "x.com" and rejects anything that is not a plain hostname,
// so nothing user-typed can inject extra fields into a rule line.
func NormalizeDomain(in string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(in))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, ":"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, "+.")
	s = strings.Trim(s, ".")
	if len(s) > 253 || !domainRe.MatchString(s) {
		return "", fmt.Errorf("%q is not a valid domain", in)
	}
	return s, nil
}

// ValidateProvider checks a user-added subscription.
func ValidateProvider(p Provider) (Provider, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.URL = strings.TrimSpace(p.URL)
	if p.Name == "" || len(p.Name) > 60 {
		return p, errors.New("name must be 1-60 characters")
	}
	if ProviderKey(p.Name) == "" {
		return p, errors.New("name needs at least one letter or digit")
	}
	u, err := url.Parse(p.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return p, errors.New("URL must start with https:// (or http://)")
	}
	return p, nil
}

var keyRe = regexp.MustCompile(`[^a-z0-9]+`)

// ProviderKey is the provider's id inside the Mihomo config.
func ProviderKey(name string) string {
	return strings.Trim(keyRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// ValidateRegex checks a user-supplied exclude pattern.
func ValidateRegex(s string) error {
	if s == "" {
		return nil
	}
	_, err := regexp.Compile("(?i)(" + s + ")")
	return err
}

// Sanitize repairs invalid or missing values after loading.
func (s *Settings) Sanitize() {
	d := Default()
	switch s.Mode {
	case ModeSmart, ModeGlobal, ModeOff:
	default:
		s.Mode = d.Mode
	}
	if s.MixedPort < 1024 || s.MixedPort > 65535 {
		s.MixedPort = d.MixedPort
	}
	if s.DesyncStrategy == "" {
		s.DesyncStrategy = d.DesyncStrategy
	}
	if ValidateRegex(s.ExcludeRegions) != nil {
		s.ExcludeRegions = d.ExcludeRegions
	}
	if s.Trusted == nil {
		s.Trusted = map[string]string{}
	}
	var ps []Provider
	seen := map[string]bool{}
	for _, p := range s.Providers {
		p, err := ValidateProvider(p)
		k := ProviderKey(p.Name)
		if err != nil || seen[k] {
			continue
		}
		seen[k] = true
		ps = append(ps, p)
	}
	s.Providers = ps
	s.Sites = cleanSites(s.Sites)
}

func cleanSites(in []Site) []Site {
	m := map[string]Site{}
	for _, st := range in {
		d, err := NormalizeDomain(st.Domain)
		if err != nil {
			continue
		}
		st.Domain = d
		if st.Method != MethodDesync && st.Method != MethodOff {
			st.Method = MethodTunnel
		}
		if p, err := NormalizeDomain(st.Parent); err != nil || p == d {
			st.Parent = ""
		} else {
			st.Parent = p
		}
		switch st.Status {
		case "open", "desync", "tunnel", "unreachable":
		default:
			st.Status = ""
		}
		m[d] = st
	}
	out := make([]Site, 0, len(m))
	for _, st := range m {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out
}

// MergeSites layers the user's own list over the shared remote list. Local
// entries win; remote entries the user removed stay removed.
func MergeSites(remote, local []Site, removed []string) []Site {
	gone := map[string]bool{}
	for _, d := range removed {
		gone[d] = true
	}
	all := []Site{}
	for _, r := range remote {
		if !gone[r.Domain] {
			all = append(all, r)
		}
	}
	all = append(all, local...) // later entries override earlier ones in cleanSites
	return cleanSites(all)
}

// ParseList reads the shared list format. Each line holds one or more
// domains and an optional method word, so a site and the other domains it
// depends on can share a line: "x.com twimg.com t.co desync". Lines starting
// with # (or text after #) are comments.
func ParseList(text string) []Site {
	var out []Site
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		m := MethodTunnel
		var doms []string
		for _, tok := range strings.Fields(line) {
			switch tok {
			case MethodDesync:
				m = MethodDesync
			case MethodTunnel:
				m = MethodTunnel
			default:
				if d, err := NormalizeDomain(tok); err == nil {
					doms = append(doms, d)
				}
			}
		}
		for i, d := range doms {
			st := Site{Domain: d, Method: m}
			if i > 0 {
				st.Parent = doms[0] // the first domain on a line is the main site
			}
			out = append(out, st)
		}
	}
	return out
}

// Active drops sites that were tested and need no help, so they are not
// routed through anything.
func Active(sites []Site) []Site {
	out := make([]Site, 0, len(sites))
	for _, s := range sites {
		if s.Status != "open" && s.Method != MethodOff {
			out = append(out, s)
		}
	}
	return out
}

// OffSites are sites the user explicitly set to Off. They get an explicit
// DIRECT rule so they stay untouched even under a routed parent domain.
func OffSites(sites []Site) []Site {
	var out []Site
	for _, s := range sites {
		if s.Method == MethodOff {
			out = append(out, s)
		}
	}
	return out
}

// Effective is how a site is handled now: off, desync or tunnel.
func (s Site) Effective() string {
	if s.Status == "open" || s.Method == MethodOff {
		return MethodOff
	}
	return s.Method
}

// Covers reports whether a rule for one of sites already matches host.
func Covers(sites []Site, host string) bool {
	for _, s := range sites {
		if host == s.Domain || strings.HasSuffix(host, "."+s.Domain) {
			return true
		}
	}
	return false
}

var secondLevel = map[string]bool{"co": true, "com": true, "org": true, "net": true, "gov": true, "edu": true, "ac": true, "or": true, "ne": true, "go": true}

// sharedInfra are platforms used by millions of unrelated sites; a rule for
// one of these must name the exact host, never the whole platform.
var sharedInfra = map[string]bool{
	"cloudfront.net": true, "amazonaws.com": true, "googleapis.com": true, "gstatic.com": true,
	"googleusercontent.com": true, "akamaihd.net": true, "akamaized.net": true, "fastly.net": true,
	"fastlylb.net": true, "cloudflare.com": true, "azureedge.net": true, "github.io": true,
	"githubusercontent.com": true, "jsdelivr.net": true, "unpkg.com": true, "cdnjs.com": true,
	"bootstrapcdn.com": true, "googletagmanager.com": true, "google.com": true, "gvt1.com": true,
	"vercel.app": true, "netlify.app": true, "pages.dev": true, "workers.dev": true, "herokuapp.com": true,
	"blogspot.com": true, "wordpress.com": true, "b-cdn.net": true, "edgekey.net": true, "edgesuite.net": true,
}

// BaseDomain approximates the registrable domain ("pbs.twimg.com" → "twimg.com").
func BaseDomain(host string) string {
	l := strings.Split(host, ".")
	n := len(l)
	if n <= 2 {
		return host
	}
	if len(l[n-1]) == 2 && secondLevel[l[n-2]] && n >= 3 {
		return strings.Join(l[n-3:], ".")
	}
	return strings.Join(l[n-2:], ".")
}

// RuleDomain is what to put in the site list for a host that needs unblocking:
// its registrable domain, or the exact host when that domain is shared
// infrastructure.
func RuleDomain(host string) string {
	b := BaseDomain(host)
	if sharedInfra[b] {
		return host
	}
	return b
}

// Store is a concurrency-safe, persisted Settings.
type Store struct {
	mu   sync.Mutex
	path string
	s    Settings
	// FirstRun is true when no settings file existed.
	FirstRun bool
}

// Open loads settings from disk, falling back to defaults.
func Open(p paths.Paths) (*Store, error) {
	st := &Store{path: p.Settings}
	b, err := os.ReadFile(p.Settings)
	switch {
	case errors.Is(err, os.ErrNotExist):
		st.s = Default()
		st.FirstRun = true
		return st, st.save()
	case err != nil:
		return nil, err
	}
	s := Default()
	if err := json.Unmarshal(b, &s); err != nil {
		// Corrupt file: keep a copy and start fresh rather than refuse to run.
		_ = os.Rename(p.Settings, p.Settings+".corrupt")
		s = Default()
	}
	s.Sanitize()
	st.s = s
	return st, st.save()
}

// Get returns a deep copy.
func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return clone(st.s)
}

// Update applies fn to a copy, sanitizes, saves, and swaps it in.
func (st *Store) Update(fn func(*Settings) error) (Settings, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := clone(st.s)
	if err := fn(&c); err != nil {
		return clone(st.s), err
	}
	c.Sanitize()
	old := st.s
	st.s = c
	if err := st.save(); err != nil {
		st.s = old
		return clone(old), err
	}
	return clone(c), nil
}

func (st *Store) save() error {
	b, err := json.MarshalIndent(st.s, "", "  ")
	if err != nil {
		return err
	}
	return paths.WriteFileAtomic(st.path, b, 0o600)
}

func clone(s Settings) Settings {
	b, _ := json.Marshal(s)
	var c Settings
	_ = json.Unmarshal(b, &c)
	if c.Trusted == nil {
		c.Trusted = map[string]string{}
	}
	return c
}
