// Package nodes reads the user's own servers from share links or a WireGuard
// config and turns them into Mihomo proxy entries.
package nodes

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Node is one parsed server.
type Node struct {
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Server string         `json:"server"`
	Port   int            `json:"port"`
	Raw    string         `json:"raw"` // what the user pasted (stored encrypted)
	Proxy  map[string]any `json:"-"`
}

// Local reports whether the node is a proxy program on this computer
// (Tor, Psiphon and similar).
func (n Node) Local() bool {
	ip := net.ParseIP(n.Server)
	return n.Server == "localhost" || (ip != nil && ip.IsLoopback())
}

// Split cuts pasted text into one chunk per node: share links are one per
// line, a WireGuard config is everything from [Interface] to the next one.
func Split(text string) []string {
	var out []string
	var wg []string
	flush := func() {
		if len(wg) > 0 {
			out = append(out, strings.Join(wg, "\n"))
			wg = nil
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.EqualFold(t, "[Interface]"):
			flush()
			wg = []string{t}
		case strings.Contains(t, "://") && !strings.HasPrefix(t, "#"):
			flush()
			out = append(out, t)
		case len(wg) > 0 && t != "":
			wg = append(wg, t)
		}
	}
	flush()
	return out
}

// Parse reads one link or WireGuard config.
func Parse(raw string) (Node, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 4096 {
		return Node{}, errors.New("too long to be a server link")
	}
	var n Node
	var err error
	switch {
	case strings.HasPrefix(strings.ToLower(raw), "[interface]"):
		n, err = wireguard(raw)
	case strings.HasPrefix(raw, "vmess://"):
		n, err = vmess(raw)
	default:
		n, err = link(raw)
	}
	if err != nil {
		return Node{}, err
	}
	if !validHost(n.Server) {
		return Node{}, errors.New("missing or invalid server address")
	}
	if n.Port < 1 || n.Port > 65535 {
		return Node{}, errors.New("missing or invalid port")
	}
	n.Raw = raw
	n.Name = CleanName(n.Name)
	if n.Name == "" {
		n.Name = fmt.Sprintf("%s %s:%d", n.Type, n.Server, n.Port)
	}
	n.Proxy["name"], n.Proxy["server"], n.Proxy["port"] = n.Name, n.Server, n.Port
	return n, nil
}

// CleanName keeps node names short and free of control characters.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ',' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	return s
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	for _, r := range h {
		if !(r == '.' || r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func b64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "=")
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}

func truthy(s string) bool { return s == "1" || strings.EqualFold(s, "true") }

func link(raw string) (Node, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Node{}, errors.New("not a valid link")
	}
	q := u.Query()
	port, _ := strconv.Atoi(u.Port())
	n := Node{Name: u.Fragment, Server: u.Hostname(), Port: port}
	user := ""
	pass, hasPass := "", false
	if u.User != nil {
		user = u.User.Username()
		pass, hasPass = u.User.Password()
	}
	sni := q.Get("sni")
	if sni == "" {
		sni = q.Get("peer")
	}
	p := map[string]any{"udp": true}
	n.Proxy = p
	switch strings.ToLower(u.Scheme) {
	case "vless":
		n.Type = "vless"
		if user == "" {
			return n, errors.New("vless link has no ID")
		}
		p["type"], p["uuid"] = "vless", user
		if f := q.Get("flow"); f != "" {
			p["flow"] = f
		}
		transport(p, q.Get("type"), q.Get("path"), q.Get("host"), q.Get("serviceName"))
		switch q.Get("security") {
		case "tls", "reality":
			p["tls"] = true
			if sni != "" {
				p["servername"] = sni
			}
			if fp := q.Get("fp"); fp != "" {
				p["client-fingerprint"] = fp
			}
			if q.Get("security") == "reality" {
				if q.Get("pbk") == "" {
					return n, errors.New("reality link has no public key")
				}
				p["reality-opts"] = map[string]any{"public-key": q.Get("pbk"), "short-id": q.Get("sid")}
				if _, ok := p["client-fingerprint"]; !ok {
					p["client-fingerprint"] = "chrome"
				}
			}
		}
	case "trojan":
		n.Type = "trojan"
		if user == "" {
			return n, errors.New("trojan link has no password")
		}
		p["type"], p["password"] = "trojan", user
		if sni != "" {
			p["sni"] = sni
		}
		if truthy(q.Get("allowInsecure")) {
			p["skip-cert-verify"] = true
		}
		transport(p, q.Get("type"), q.Get("path"), q.Get("host"), q.Get("serviceName"))
	case "hysteria2", "hy2":
		n.Type = "hysteria2"
		auth := user
		if hasPass {
			auth += ":" + pass
		}
		if auth == "" {
			return n, errors.New("hysteria2 link has no password")
		}
		p["type"], p["password"] = "hysteria2", auth
		delete(p, "udp")
		if sni != "" {
			p["sni"] = sni
		}
		if truthy(q.Get("insecure")) {
			p["skip-cert-verify"] = true
		}
		if o := q.Get("obfs"); o != "" {
			p["obfs"], p["obfs-password"] = o, q.Get("obfs-password")
		}
		if n.Port == 0 {
			n.Port = 443
		}
	case "ss":
		n.Type = "ss"
		method, secret := user, pass
		if !hasPass {
			if user != "" { // ss://base64(method:password)@host:port
				d, err := b64(user)
				if err != nil {
					return n, errors.New("ss link is not readable")
				}
				method, secret, _ = strings.Cut(string(d), ":")
			} else { // ss://base64(method:password@host:port)
				d, err := b64(u.Host)
				if err != nil {
					return n, errors.New("ss link is not readable")
				}
				inner, err := url.Parse("ss://" + string(d))
				if err != nil || inner.User == nil {
					return n, errors.New("ss link is not readable")
				}
				n.Server = inner.Hostname()
				n.Port, _ = strconv.Atoi(inner.Port())
				method = inner.User.Username()
				secret, _ = inner.User.Password()
			}
		}
		if method == "" || secret == "" {
			return n, errors.New("ss link has no cipher or password")
		}
		p["type"], p["cipher"], p["password"] = "ss", method, secret
	case "socks5", "socks":
		n.Type = "socks5"
		p["type"] = "socks5"
		if user != "" {
			p["username"], p["password"] = user, pass
		}
	default:
		return n, errors.New("unsupported link type (use vless, hysteria2, trojan, ss, vmess, socks5 or a WireGuard config)")
	}
	return n, nil
}

func transport(p map[string]any, kind, path, host, service string) {
	switch kind {
	case "ws":
		o := map[string]any{}
		if path != "" {
			o["path"] = path
		}
		if host != "" {
			o["headers"] = map[string]any{"Host": host}
		}
		p["network"], p["ws-opts"] = "ws", o
	case "grpc":
		p["network"], p["grpc-opts"] = "grpc", map[string]any{"grpc-service-name": service}
	}
}

func vmess(raw string) (Node, error) {
	d, err := b64(strings.TrimPrefix(raw, "vmess://"))
	if err != nil {
		return Node{}, errors.New("vmess link is not readable")
	}
	var v map[string]any
	if json.Unmarshal(d, &v) != nil {
		return Node{}, errors.New("vmess link is not readable")
	}
	str := func(k string) string {
		switch x := v[k].(type) {
		case string:
			return x
		case float64:
			return strconv.Itoa(int(x))
		}
		return ""
	}
	port, _ := strconv.Atoi(str("port"))
	aid, _ := strconv.Atoi(str("aid"))
	if str("id") == "" {
		return Node{}, errors.New("vmess link has no ID")
	}
	p := map[string]any{"type": "vmess", "uuid": str("id"), "alterId": aid, "cipher": "auto", "udp": true}
	transport(p, str("net"), str("path"), str("host"), str("path"))
	if str("tls") == "tls" {
		p["tls"] = true
		if s := str("sni"); s != "" {
			p["servername"] = s
		}
	}
	return Node{Name: str("ps"), Type: "vmess", Server: str("add"), Port: port, Proxy: p}, nil
}

func wireguard(raw string) (Node, error) {
	kv := map[string]string{}
	for _, l := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if _, seen := kv[k]; !seen {
			kv[k] = strings.TrimSpace(v)
		}
	}
	host, ps, err := net.SplitHostPort(kv["endpoint"])
	if err != nil {
		return Node{}, errors.New("WireGuard config has no Endpoint")
	}
	port, _ := strconv.Atoi(ps)
	key := func(name string) (string, error) {
		v := kv[name]
		if b, err := base64.StdEncoding.DecodeString(v); err != nil || len(b) != 32 {
			return "", fmt.Errorf("WireGuard config: %s is missing or not a key", name)
		}
		return v, nil
	}
	priv, err := key("privatekey")
	if err != nil {
		return Node{}, err
	}
	pub, err := key("publickey")
	if err != nil {
		return Node{}, err
	}
	p := map[string]any{"type": "wireguard", "private-key": priv, "public-key": pub, "udp": true,
		"allowed-ips": []string{"0.0.0.0/0"}, "mtu": 1280, "remote-dns-resolve": true, "dns": []string{"1.1.1.1", "1.0.0.1"}}
	if kv["presharedkey"] != "" {
		psk, err := key("presharedkey")
		if err != nil {
			return Node{}, err
		}
		p["pre-shared-key"] = psk
	}
	if m, err := strconv.Atoi(kv["mtu"]); err == nil && m >= 576 && m <= 1500 {
		p["mtu"] = m
	}
	for _, a := range strings.Split(kv["address"], ",") {
		ip := net.ParseIP(strings.Split(strings.TrimSpace(a), "/")[0])
		if ip != nil && ip.To4() != nil {
			p["ip"] = ip.String()
			break
		}
	}
	if p["ip"] == nil {
		return Node{}, errors.New("WireGuard config has no IPv4 Address")
	}
	return Node{Type: "wireguard", Server: host, Port: port, Proxy: p}, nil
}
