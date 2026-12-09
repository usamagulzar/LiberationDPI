package warp

import (
	"testing"

	"github.com/usamagulzar/liberationdpi/internal/paths"
)

func TestParse(t *testing.T) {
	raw := []byte(`{"id":"dev1","config":{"client_id":"AQID","peers":[{"public_key":"bmOUmd"}],"interface":{"addresses":{"v4":"172.16.0.2","v6":"fd01::2"}}}}`)
	p, err := parse(raw, "privkey")
	if err != nil {
		t.Fatal(err)
	}
	if p.IPv4 != "172.16.0.2" || p.PublicKey != "bmOUmd" || p.PrivateKey != "privkey" || len(p.Reserved) != 3 || p.Reserved[2] != 3 {
		t.Fatalf("%+v", p)
	}
	if _, err := parse([]byte(`{"config":{"peers":[]}}`), "k"); err == nil {
		t.Fatal("missing peer must fail")
	}
}

func TestSaveLoad(t *testing.T) {
	p, _ := paths.At(t.TempDir())
	if prof, err := Load(p); prof != nil || err != nil {
		t.Fatal("no profile expected")
	}
	in := &Profile{PrivateKey: "a", PublicKey: "b", IPv4: "172.16.0.2"}
	if err := Save(p, in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(p)
	if err != nil || out.PrivateKey != "a" {
		t.Fatalf("%+v %v", out, err)
	}
}
