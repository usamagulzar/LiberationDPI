package engine

import (
	"reflect"
	"testing"

	"github.com/usamagulzar/liberationdpi/internal/settings"
)

func TestExtractHosts(t *testing.T) {
	html := `<link rel="stylesheet" href="https://abs.twimg.com/responsive-web/main.css">
<script src="//cdn.example-cdn.net/app.js"></script>
<script>var api="https:\/\/api.x.com\/1.1\/"; var u='https://pbs.twimg.com/media';</script>
<a href="https://t.co/abc">x</a> <svg xmlns="http://www.w3.org/2000/svg"></svg>
<img src="https://www.w3.org/x.png"> see https://help.x.com.`
	got := extractHosts(html)
	want := map[string]bool{"abs.twimg.com": true, "cdn.example-cdn.net": true, "api.x.com": true, "pbs.twimg.com": true, "t.co": true, "www.w3.org": true, "help.x.com": true}
	seen := map[string]bool{}
	for _, h := range got {
		if !want[h] {
			t.Errorf("unexpected host %q", h)
		}
		seen[h] = true
	}
	for h := range want {
		if !seen[h] {
			t.Errorf("missed host %q", h)
		}
	}
	want = map[string]bool{}
	if len(want) != 0 {
		t.Errorf("missed hosts: %v", want)
	}
}

func TestUsableFilters(t *testing.T) {
	existing := []settings.Site{{Domain: "x.com", Method: "tunnel"}}
	in := []string{"api.x.com", "abs.twimg.com", "ABS.twimg.com", "www.w3.org", "app.js", "bundle.min.js", "t.co", "bad host", "x.com"}
	got := usable(in, existing, "")
	want := []string{"abs.twimg.com", "t.co"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("usable = %v, want %v", got, want)
	}
	var many []string
	for i := 0; i < 100; i++ {
		many = append(many, "h"+string(rune('a'+i%26))+string(rune('a'+i/26))+".example-site.net")
	}
	if n := len(usable(many, nil, "")); n != maxCandidates {
		t.Errorf("cap: got %d", n)
	}
}

func TestAssetURLs(t *testing.T) {
	html := `<script src="/static/main.js"></script><script src='https://cdn.x.com/a.js'></script><link rel=stylesheet href="theme.css?v=3"><script src="data:text/javascript,1"></script>`
	got := assetURLs("https://example.org/a/", html)
	want := []string{"https://example.org/static/main.js", "https://cdn.x.com/a.js", "https://example.org/a/theme.css?v=3"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("assetURLs = %v", got)
	}
}
