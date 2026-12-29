// Package core installs, configures and supervises the Mihomo engine.
package core

import (
	"encoding/json"
	"fmt"

	"github.com/usamagulzar/liberationdpi/internal/nodes"
	"github.com/usamagulzar/liberationdpi/internal/settings"
	"github.com/usamagulzar/liberationdpi/internal/warp"
)

// Group names used across the app.
const (
	GroupExit      = "Exit"       // what rules route to; user-selectable
	GroupSmart     = "Smart-Exit" // WARP first, community nodes second
	GroupWarp      = "WARP-Auto"
	GroupNodes     = "Nodes-Auto"
	GroupNodesFall = "Nodes-Fallback"
	GroupMine      = "My-Nodes"
	ProbeListener  = "probe-in"
)

const healthURL = "https://www.gstatic.com/generate_204"

// Options are runtime values that are not user settings.
type Options struct {
	Secret         string
	ControllerPort int
	ProbePort      int // local port whose traffic always goes to Exit (for tests)
	ExeName        string
	Warp           *warp.Profile // nil = WARP tier unavailable
	Sites          []settings.Site
	Direct         []settings.Site // sites set to Off
	Nodes          []nodes.Node    // the user's own servers, tried first
	// Compat renders the plain config (inline rules, no extras) used when
	// the engine refuses the full one.
	Compat bool
}

const baseExclude = `(?i)(expired|traffic|流量|过期|剩余|订阅|官网|group|频道|telegram)`

// lanCIDRs always stay direct.
var lanCIDRs = []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "224.0.0.0/4"}

// Build renders the Mihomo config. The output is JSON, which Mihomo's YAML
// parser reads natively; generating it with encoding/json means no
// user-supplied name, URL or regex can break the file's structure.
func Build(s settings.Settings, o Options) ([]byte, error) {
	cfg := map[string]any{
		"mixed-port":          s.MixedPort,
		"bind-address":        "127.0.0.1",
		"allow-lan":           false,
		"mode":                "rule",
		"log-level":           "warning",
		"ipv6":                false,
		"unified-delay":       true,
		"tcp-concurrent":      true,
		"find-process-mode":   "strict",
		"external-controller": fmt.Sprintf("127.0.0.1:%d", o.ControllerPort),
		"secret":              o.Secret,
		"profile":             map[string]any{"store-selected": true, "store-fake-ip": true},
		"dns":                 dnsBlock(),
	}
	if s.TUN {
		cfg["tun"] = map[string]any{
			"enable":                true,
			"stack":                 "mixed",
			"auto-route":            true,
			"auto-detect-interface": true,
			"strict-route":          true,
			"dns-hijack":            []string{"any:53", "tcp://any:53"},
		}
	}

	// Proxy providers (community nodes).
	exclude := baseExclude
	if s.ExcludeRegions != "" {
		exclude = `(?i)(expired|traffic|流量|过期|剩余|订阅|官网|group|频道|telegram|` + s.ExcludeRegions + `)`
	}
	providers := map[string]any{}
	var use []string
	for _, p := range s.Providers {
		if !p.Enabled || !s.PublicNodes { // volunteer nodes only when the user allows them
			continue
		}
		key := settings.ProviderKey(p.Name)
		providers[key] = map[string]any{
			"type":           "http",
			"url":            p.URL,
			"interval":       21600, // 6 h: fewer downloads
			"path":           "./providers/" + key + ".yaml",
			"exclude-type":   "http|socks5|ssr",
			"exclude-filter": exclude,
			"health-check": map[string]any{
				"enable": true, "interval": 900, "timeout": 5000, "lazy": true, "url": healthURL,
			},
		}
		if s.StrictNodes && !o.Compat {
			// refuse volunteer servers that ask us to skip TLS verification
			providers[key].(map[string]any)["override"] = map[string]any{"skip-cert-verify": false}
		}
		use = append(use, key)
	}
	if len(providers) > 0 {
		cfg["proxy-providers"] = providers
	}

	// WARP outbounds.
	var groups []map[string]any
	var smart []string
	var proxies []map[string]any
	var mine []string
	for _, n := range o.Nodes {
		proxies = append(proxies, n.Proxy)
		mine = append(mine, n.Name)
	}
	if len(mine) > 0 {
		groups = append(groups, map[string]any{
			"name": GroupMine, "type": "url-test", "proxies": mine,
			"url": healthURL, "interval": 600, "tolerance": 50, "lazy": true,
		})
		smart = append(smart, GroupMine)
	}
	if o.Warp != nil && s.WARP {
		var names []string
		for _, e := range warp.Endpoints {
			px := map[string]any{
				"name":               e.Name,
				"type":               "wireguard",
				"server":             e.Server,
				"port":               e.Port,
				"ip":                 o.Warp.IPv4,
				"private-key":        o.Warp.PrivateKey,
				"public-key":         o.Warp.PublicKey,
				"allowed-ips":        []string{"0.0.0.0/0"},
				"udp":                true,
				"mtu":                1280,
				"remote-dns-resolve": true,
				"dns":                []string{"1.1.1.1", "1.0.0.1"},
			}
			if len(o.Warp.Reserved) == 3 {
				px["reserved"] = o.Warp.Reserved
			}
			if e.Obf {
				px["amnezia-wg-option"] = map[string]any{"jc": 120, "s1": 0, "s2": 0}
			}
			proxies = append(proxies, px)
			names = append(names, e.Name)
		}
		groups = append(groups, map[string]any{
			"name": GroupWarp, "type": "url-test", "proxies": names,
			"url": healthURL, "interval": 600, "tolerance": 50, "lazy": true,
		})
		smart = append(smart, GroupWarp)
	}
	if len(proxies) > 0 {
		cfg["proxies"] = proxies
	}
	if len(use) > 0 {
		groups = append(groups,
			map[string]any{"name": GroupNodes, "type": "url-test", "use": use,
				"url": healthURL, "interval": 600, "tolerance": 50, "lazy": true},
			map[string]any{"name": GroupNodesFall, "type": "fallback", "use": use,
				"url": healthURL, "interval": 600, "lazy": true},
		)
		smart = append(smart, GroupNodes)
	}
	if len(smart) == 0 {
		smart = []string{"DIRECT"} // nothing configured; UI warns about this
	}
	groups = append(groups, map[string]any{
		"name": GroupSmart, "type": "fallback", "proxies": smart,
		"url": healthURL, "interval": 300, "lazy": true,
	})
	exitList := []string{GroupSmart}
	for _, g := range groups {
		if n := g["name"].(string); n != GroupSmart {
			exitList = append(exitList, n)
		}
	}
	exit := map[string]any{"name": GroupExit, "type": "select", "proxies": append(exitList, mine...)}
	if len(use) > 0 {
		exit["use"] = use // lets the user pin a single node
	}
	groups = append([]map[string]any{exit}, groups...)
	cfg["proxy-groups"] = groups

	// Inbound used by the app's own diagnostics: always exits via Exit.
	cfg["listeners"] = []map[string]any{{
		"name": ProbeListener, "type": "mixed", "port": o.ProbePort,
		"listen": "127.0.0.1", "proxy": GroupExit,
	}}

	if s.BlockAds {
		cfg["rule-providers"] = map[string]any{
			"ads": map[string]any{
				"type": "http", "behavior": "domain", "format": "mrs", "interval": 86400,
				"url":  "https://github.com/MetaCubeX/meta-rules-dat/raw/meta/geo/geosite/category-ads-all.mrs",
				"path": "./rules/ads.mrs",
			},
		}
	}
	if !o.Compat {
		sets, _ := cfg["rule-providers"].(map[string]any)
		if sets == nil {
			sets = map[string]any{}
		}
		for _, n := range SetNames {
			sets[n] = map[string]any{"type": "file", "behavior": "domain", "format": "text", "path": "./" + SetPath(n)}
		}
		cfg["rule-providers"] = sets
		// Read the site name from the connection itself, so rules still work
		// when a browser uses its own secure DNS.
		cfg["sniffer"] = map[string]any{
			"enable": true, "parse-pure-ip": true, "override-destination": false,
			"sniff": map[string]any{
				"HTTP": map[string]any{"ports": []any{80, "8080-8880"}},
				"TLS":  map[string]any{"ports": []any{443, 8443}},
				"QUIC": map[string]any{"ports": []any{443, 8443}},
			},
		}
	}
	cfg["rules"] = Rules(s, o)
	return json.MarshalIndent(cfg, "", "  ")
}

// Rules builds the routing table:
//  1. the app's own traffic goes direct (so diagnostics test the real path)
//  2. LAN stays direct
//  3. optional ad blocking
//  4. desync sites go direct (GoodbyeDPI reshapes them on the wire)
//  5. tunnel sites go to Exit
//  6. everything else: direct (smart) or Exit (global)
func Rules(s settings.Settings, o Options) []string {
	var r []string
	if o.ExeName != "" {
		r = append(r, "PROCESS-NAME,"+o.ExeName+",DIRECT")
	}
	for _, c := range lanCIDRs {
		r = append(r, "IP-CIDR,"+c+",DIRECT,no-resolve")
	}
	if s.BlockAds {
		r = append(r, "RULE-SET,ads,REJECT")
	}
	// Proxy programs on this computer (Tor, Psiphon) must not loop into us.
	for _, n := range o.Nodes {
		if n.Local() {
			r = append(r, "PROCESS-NAME,tor.exe,DIRECT", "PROCESS-NAME,psiphon-tunnel-core.exe,DIRECT")
			break
		}
	}
	if o.Compat {
		for _, st := range o.Direct {
			r = append(r, "DOMAIN-SUFFIX,"+st.Domain+",DIRECT")
		}
		for _, st := range o.Sites {
			if st.Method == settings.MethodDesync && s.Desync {
				r = append(r, "DOMAIN-SUFFIX,"+st.Domain+",DIRECT")
			}
		}
		for _, st := range o.Sites {
			if st.Method == settings.MethodTunnel || !s.Desync {
				r = append(r, "DOMAIN-SUFFIX,"+st.Domain+","+GroupExit)
			}
		}
	} else {
		if s.Desync {
			// DPI bypass works on TCP only; refusing QUIC makes browsers
			// switch to TCP at once instead of hanging.
			for _, n := range []string{"ldpi-pin-desync", "ldpi-desync"} {
				r = append(r, "AND,((NETWORK,UDP),(DST-PORT,443),(RULE-SET,"+n+")),REJECT")
			}
		}
		for _, n := range SetNames {
			r = append(r, "RULE-SET,"+n+","+setPolicy(n))
		}
	}
	if s.Mode == settings.ModeGlobal {
		r = append(r, "MATCH,"+GroupExit)
	} else {
		r = append(r, "MATCH,DIRECT")
	}
	return r
}

func dnsBlock() map[string]any {
	return map[string]any{
		"enable":         true,
		"ipv6":           false,
		"listen":         "127.0.0.1:1053",
		"enhanced-mode":  "fake-ip",
		"fake-ip-range":  "198.18.0.1/16",
		"respect-rules":  true,
		"fake-ip-filter": []string{"*.lan", "*.local", "*.localdomain", "+.msftconnecttest.com", "+.msftncsi.com", "time.windows.com", "+.ntp.org", "+.stun.*.*", "+.stun.*.*.*"},
		// Plain DNS is only used to bootstrap; real lookups are DoH by IP.
		"default-nameserver":      []string{"1.1.1.1", "8.8.8.8"},
		"nameserver":              []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"},
		"proxy-server-nameserver": []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"},
	}
}
