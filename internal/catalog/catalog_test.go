package catalog

import "testing"

func TestCatalog(t *testing.T) {
	cats := All()
	if len(cats) < 15 {
		t.Fatalf("only %d categories", len(cats))
	}
	total, seen := 0, map[string]bool{}
	for _, c := range cats {
		if len(c.Sites) == 0 {
			t.Errorf("empty category %q", c.Name)
		}
		for _, s := range c.Sites {
			if seen[s.Domain] {
				t.Errorf("duplicate %s", s.Domain)
			}
			seen[s.Domain] = true
			total++
		}
	}
	if total < 500 {
		t.Fatalf("only %d sites", total)
	}
	if !seen["youtube.com"] || !seen["telegram.org"] {
		t.Fatal("well-known sites missing")
	}
	t.Logf("%d categories, %d sites", len(cats), total)
}
