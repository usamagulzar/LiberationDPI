package icon

import "testing"

func TestIconResource(t *testing.T) {
	b := IconResource(32, Green)
	if want := 40 + 32*32*4 + 4*32; len(b) != want {
		t.Fatalf("len=%d want %d", len(b), want)
	}
	img := Draw(32, Green)
	if img.NRGBAAt(0, 0).A != 0 || img.NRGBAAt(16, 24).A == 0 {
		t.Fatal("shape not drawn as expected")
	}
}
