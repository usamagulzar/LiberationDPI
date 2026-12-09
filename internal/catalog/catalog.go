// Package catalog holds the built-in list of popular sites, grouped by
// category, that the user can tick and test on their own connection.
package catalog

import (
	_ "embed"
	"strings"

	"github.com/usamagulzar/liberationdpi/internal/settings"
)

//go:embed catalog.txt
var raw string

// Site is one catalog entry.
type Site struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

// Category is a named group of sites.
type Category struct {
	Name  string `json:"name"`
	Sites []Site `json:"sites"`
}

// All parses the embedded catalog. Invalid and duplicate domains are dropped.
func All() []Category { return parse(raw) }

func parse(text string) []Category {
	var out []Category
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			name := strings.TrimSpace(strings.TrimPrefix(line, "#"))
			// Header lines directly before the first blank-separated group
			// are comments; a category header has no sentence punctuation.
			if name != "" && !strings.ContainsAny(name, ".:\"") {
				out = append(out, Category{Name: name})
			}
			continue
		}
		if len(out) == 0 {
			continue
		}
		dom, name, _ := strings.Cut(line, "|")
		d, err := settings.NormalizeDomain(strings.TrimSpace(dom))
		if err != nil || seen[d] {
			continue
		}
		seen[d] = true
		name = strings.TrimSpace(name)
		if name == "" {
			name = d
		}
		c := &out[len(out)-1]
		c.Sites = append(c.Sites, Site{Domain: d, Name: name})
	}
	return out
}
