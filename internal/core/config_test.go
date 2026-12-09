package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/usamagulzar/liberationdpi/internal/settings"
	"github.com/usamagulzar/liberationdpi/internal/warp"
)

func build(t *testing.T, s settings.Settings, o Options) map[string]any {
	t.Helper()
	b, err := Build(s, o)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("config is not valid JSON/YAML: %v", err)
	}
	return m
}

func groupNames(m map[string]any) []string {
	var n []string
	for _, g := range m["proxy-groups"].([]any) {
		n = append(n, g.(map[string]any)["name"].(string))
	}
	return n
}

func TestPublicNodesOffByDefault(t *testing.T) {
	s := settings.Default()
	o := Options{Secret: "s", ControllerPort: 1, ProbePort: 2,
		Warp: &warp.Profile{PrivateKey: "p", PublicKey: "q", IPv4: "172.16.0.2"}}
	m := build(t, s, o)
	if got := strings.Join(groupNames(m), ","); got != "Exit,WARP-Auto,Smart-Exit" {
		t.Errorf("groups = %s", got)
	}
	if _, ok := m["proxy-providers"]; ok {
		t.Error("no community providers unless allowed")
	}
}

func TestBuildSmartWithWarpAndNodes(t *testing.T) {
	s := settings.Default()
	if s.PublicNodes {
		t.Error("volunteer nodes must be off by default")
	}
	s.PublicNodes = true
	o := Options{Secret: "s3cret", ControllerPort: 1234, ProbePort: 5678, ExeName: "LiberationDPI.exe",
		Warp:  &warp.Profile{PrivateKey: "priv", PublicKey: "pub", IPv4: "172.16.0.2", Reserved: []int{1, 2, 3}},
		Sites: []settings.Site{{Domain: "x.com", Method: settings.MethodTunnel}, {Domain: "yt.com", Method: settings.MethodDesync}}}
	m := build(t, s, o)

	if m["secret"] != "s3cret" || m["external-controller"] != "127.0.0.1:1234" {
		t.Error("controller must be loopback with a secret")
	}
	if m["allow-lan"] != false || m["bind-address"] != "127.0.0.1" {
		t.Error("proxy must not be exposed to the LAN")
	}
	if _, ok := m["tun"]; !ok {
		t.Error("TUN expected when enabled")
	}
	if _, ok := m["external-ui-url"]; ok {
		t.Error("no unverified dashboard download")
	}
	got := strings.Join(groupNames(m), ",")
	if got != "Exit,WARP-Auto,Nodes-Auto,Nodes-Fallback,Smart-Exit" {
		t.Errorf("groups = %s", got)
	}
	rules := m["rules"].([]any)
	var rs []string
	for _, r := range rules {
		rs = append(rs, r.(string))
	}
	joined := strings.Join(rs, "\n")
	if rs[0] != "PROCESS-NAME,LiberationDPI.exe,DIRECT" {
		t.Errorf("first rule = %s", rs[0])
	}
	if !strings.Contains(joined, "DOMAIN-SUFFIX,yt.com,DIRECT") || !strings.Contains(joined, "DOMAIN-SUFFIX,x.com,Exit") {
		t.Errorf("site rules wrong:\n%s", joined)
	}
	if strings.Index(joined, "yt.com") > strings.Index(joined, "x.com,Exit") {
		t.Error("desync rules must come before tunnel rules")
	}
	if rs[len(rs)-1] != "MATCH,DIRECT" {
		t.Errorf("smart mode must end in MATCH,DIRECT, got %s", rs[len(rs)-1])
	}
	l := m["listeners"].([]any)[0].(map[string]any)
	if l["proxy"] != "Exit" || l["listen"] != "127.0.0.1" {
		t.Errorf("probe listener = %v", l)
	}
	px := m["proxies"].([]any)
	if len(px) != len(warp.Endpoints) {
		t.Errorf("warp proxies = %d", len(px))
	}
}

func TestBuildGlobalNoExits(t *testing.T) {
	s := settings.Default()
	s.Mode = settings.ModeGlobal
	s.TUN = false
	s.WARP = false
	for i := range s.Providers {
		s.Providers[i].Enabled = false
	}
	m := build(t, s, Options{Secret: "x", ControllerPort: 1, ProbePort: 2})
	if _, ok := m["tun"]; ok {
		t.Error("TUN must be absent when disabled")
	}
	if _, ok := m["proxy-providers"]; ok {
		t.Error("no providers expected")
	}
	if got := strings.Join(groupNames(m), ","); got != "Exit,Smart-Exit" {
		t.Errorf("groups = %s", got)
	}
	rules := m["rules"].([]any)
	if rules[len(rules)-1] != "MATCH,Exit" {
		t.Error("global mode must end in MATCH,Exit")
	}
}

func TestDesyncDisabledRoutesDesyncSitesToTunnel(t *testing.T) {
	s := settings.Default()
	s.Desync = false
	rs := Rules(s, Options{Sites: []settings.Site{{Domain: "yt.com", Method: settings.MethodDesync}}})
	if !strings.Contains(strings.Join(rs, "\n"), "DOMAIN-SUFFIX,yt.com,Exit") {
		t.Errorf("rules = %v", rs)
	}
}

func TestHostileProviderValuesStayInsideStrings(t *testing.T) {
	s := settings.Default()
	s.Providers = []settings.Provider{{Name: "evil\"\nrules: [MATCH,REJECT]", URL: "https://x.y/\"\n- MATCH,REJECT", Enabled: true}}
	m := build(t, s, Options{Secret: "x"})
	rules := m["rules"].([]any)
	for _, r := range rules {
		if r == "MATCH,REJECT" {
			t.Fatal("provider value escaped into rules")
		}
	}
}
