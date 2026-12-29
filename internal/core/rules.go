package core

import (
	"sort"
	"strings"

	"github.com/usamagulzar/liberationdpi/internal/settings"
)

// The site list lives in rule files that Mihomo can reload while running, so
// changing a site never restarts the engine or drops other connections.
//
// "pin" sets hold entries that sit under a broader entry with a different
// method (cdn.example.com set to WARP while example.com is Off). They are
// matched first so the most specific entry wins.
var SetNames = []string{"ldpi-pin-off", "ldpi-pin-desync", "ldpi-pin-tunnel", "ldpi-off", "ldpi-desync", "ldpi-tunnel"}

// setPlaceholder keeps a set non-empty; .invalid never resolves (RFC 2606).
const setPlaceholder = "+.ldpi.invalid"

// SetPath is a set's file, relative to the engine's home directory.
func SetPath(name string) string { return "rules/" + name + ".txt" }

// RuleSets renders the content of every set.
func RuleSets(s settings.Settings, o Options) map[string]string {
	method := map[string]string{}
	for _, st := range o.Sites {
		m := settings.MethodTunnel
		if st.Method == settings.MethodDesync && s.Desync {
			m = settings.MethodDesync
		}
		method[st.Domain] = m
	}
	for _, st := range o.Direct {
		method[st.Domain] = settings.MethodOff
	}
	lines := map[string][]string{}
	for d, m := range method {
		name := "ldpi-" + m
		for p := d; ; {
			i := strings.IndexByte(p, '.')
			if i < 0 {
				break
			}
			p = p[i+1:]
			if pm, ok := method[p]; ok {
				if pm != m {
					name = "ldpi-pin-" + m
				}
				break
			}
		}
		lines[name] = append(lines[name], "+."+d)
	}
	out := map[string]string{}
	for _, n := range SetNames {
		l := lines[n]
		sort.Strings(l)
		out[n] = strings.Join(append([]string{setPlaceholder}, l...), "\n") + "\n"
	}
	return out
}

func setPolicy(name string) string {
	if strings.HasSuffix(name, "tunnel") {
		return GroupExit
	}
	return "DIRECT"
}
