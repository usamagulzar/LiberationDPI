package nodes

import (
	"encoding/base64"
	"testing"
)

func TestParseLinks(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	wg := "[Interface]\nPrivateKey = " + key + "\nAddress = 10.2.0.2/32, fd00::2/128\n\n[Peer]\nPublicKey = " + key + "\nEndpoint = 185.1.2.3:51820\n"
	vm := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"ps":"vm","add":"h.example.com","port":"443","id":"abc","aid":0,"net":"ws","path":"/p","tls":"tls"}`))
	ss := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@1.2.3.4:8388#My%20SS"
	ok := map[string]string{
		"wireguard": wg,
		"vless":     "vless://id-1@h.example.com:443?security=reality&pbk=abc&sid=01&sni=www.x.com&type=tcp&flow=xtls-rprx-vision#Home",
		"trojan":    "trojan://pw@h.example.com:443?sni=h.example.com",
		"hysteria2": "hy2://pw@h.example.com?obfs=salamander&obfs-password=o",
		"ss":        ss,
		"vmess":     vm,
		"socks5":    "socks5://127.0.0.1:9050#Tor",
	}
	for typ, raw := range ok {
		n, err := Parse(raw)
		if err != nil {
			t.Errorf("%s: %v", typ, err)
			continue
		}
		if n.Type != typ || n.Name == "" || n.Proxy["server"] == "" || n.Proxy["port"] == 0 {
			t.Errorf("%s: %+v", typ, n)
		}
	}
	for _, bad := range []string{"http://x.com", "vless://h:1", "vless://id@bad host:1", "trojan://p@h.example.com", "[Interface]\nEndpoint = a:1", "hello"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if got := Split("# note\n" + ss + "\n" + wg + "\nsocks5://127.0.0.1:9050\n"); len(got) != 3 {
		t.Errorf("Split: %d %q", len(got), got)
	}
}
