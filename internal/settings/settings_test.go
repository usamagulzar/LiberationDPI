package settings

import (
	"testing"

	"github.com/usamagulzar/liberationdpi/internal/paths"
)

func TestNormalizeDomain(t *testing.T) {
	ok := map[string]string{
		"x.com":                           "x.com",
		"https://www.X.com/home?a=1":      "www.x.com",
		"*.twimg.com":                     "twimg.com",
		"+.t.co":                          "t.co",
		"user@example.org:8443/path":      "example.org",
		"  sub.domain.co.uk.  ":           "sub.domain.co.uk",
		"http://xn--mgbh0fb.xn--kgbechtv": "xn--mgbh0fb.xn--kgbechtv",
	}
	for in, want := range ok {
		got, err := NormalizeDomain(in)
		if err != nil || got != want {
			t.Errorf("NormalizeDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "localhost", "x.com,DIRECT", "a b.com", "-x.com", "x..com", "x.com\nMATCH", "例子.com"} {
		if got, err := NormalizeDomain(bad); err == nil {
			t.Errorf("NormalizeDomain(%q) = %q, want error", bad, got)
		}
	}
}

func TestParseAndMerge(t *testing.T) {
	remote := ParseList("# shared\nx.com\ntwimg.com desync # inline comment\nbad_domain\n\n")
	if len(remote) != 2 || remote[1].Method != MethodDesync {
		t.Fatalf("ParseList = %+v", remote)
	}
	local := []Site{{Domain: "twimg.com", Method: MethodTunnel}, {Domain: "example.com", Method: "weird"}}
	got := MergeSites(remote, local, []string{"x.com"})
	want := map[string]string{"twimg.com": MethodTunnel, "example.com": MethodTunnel}
	if len(got) != len(want) {
		t.Fatalf("MergeSites = %+v", got)
	}
	for _, s := range got {
		if want[s.Domain] != s.Method {
			t.Errorf("site %s method %s, want %s", s.Domain, s.Method, want[s.Domain])
		}
	}
}

func TestValidateProvider(t *testing.T) {
	if _, err := ValidateProvider(Provider{Name: "ok", URL: "https://a.b/c"}); err != nil {
		t.Error(err)
	}
	for _, p := range []Provider{{Name: "", URL: "https://a.b"}, {Name: "x", URL: "file:///etc/passwd"}, {Name: "!!!", URL: "https://a.b"}, {Name: "x", URL: "https://"}} {
		if _, err := ValidateProvider(p); err == nil {
			t.Errorf("expected error for %+v", p)
		}
	}
	if k := ProviderKey("TS-SF Fly!"); k != "ts-sf-fly" {
		t.Errorf("ProviderKey = %q", k)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	p, err := paths.At(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := Open(p)
	if err != nil || !st.FirstRun {
		t.Fatalf("Open: %v first=%v", err, st.FirstRun)
	}
	_, err = st.Update(func(s *Settings) error {
		s.Mode = "nonsense"
		s.MixedPort = 5
		s.Sites = append(s.Sites, Site{Domain: "HTTPS://X.COM/", Method: MethodDesync})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	st2, err := Open(p)
	if err != nil || st2.FirstRun {
		t.Fatalf("reopen: %v", err)
	}
	s := st2.Get()
	if s.Mode != ModeSmart || s.MixedPort != 40000 || len(s.Sites) != 1 || s.Sites[0].Domain != "x.com" {
		t.Fatalf("sanitize failed: %+v", s)
	}
	// Get returns a copy.
	s.Providers[0].Name = "mutated"
	if st2.Get().Providers[0].Name == "mutated" {
		t.Fatal("Get leaked internal state")
	}
}

func TestGroupLinesAndCoverage(t *testing.T) {
	got := ParseList("x.com twitter.com twimg.com t.co  # twitter\nbsky.app desync\n")
	if len(got) != 5 || got[2].Domain != "twimg.com" || got[2].Method != MethodTunnel || got[4].Method != MethodDesync {
		t.Fatalf("%+v", got)
	}
	if !Covers(got, "pbs.twimg.com") || Covers(got, "nottwimg.com") || !Covers(got, "x.com") {
		t.Error("Covers wrong")
	}
	for in, want := range map[string]string{
		"pbs.twimg.com": "twimg.com", "x.com": "x.com", "news.bbc.co.uk": "bbc.co.uk",
		"d111.cloudfront.net": "d111.cloudfront.net", "api.example.org": "example.org", "static.xx.fbcdn.net": "fbcdn.net",
	} {
		if g := RuleDomain(in); g != want {
			t.Errorf("RuleDomain(%s)=%s want %s", in, g, want)
		}
	}
}

func TestTreeFieldsAndActive(t *testing.T) {
	l := ParseList("x.com twimg.com t.co desync\n")
	if len(l) != 3 || l[0].Parent != "" || l[1].Parent != "x.com" || l[2].Parent != "x.com" {
		t.Fatalf("parents wrong: %+v", l)
	}
	all := MergeSites(nil, []Site{{Domain: "a.com", Method: "tunnel", Status: "open"}, {Domain: "b.com", Method: "desync", Parent: "a.com", Status: "desync"}, {Domain: "c.com", Parent: "c.com", Status: "bogus"}}, nil)
	if len(all) != 3 || all[2].Parent != "" || all[2].Status != "" {
		t.Fatalf("cleanSites: %+v", all)
	}
	act := Active(all)
	if len(act) != 2 {
		t.Fatalf("open sites must not be routed: %+v", act)
	}
}
