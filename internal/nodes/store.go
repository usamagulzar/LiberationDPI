package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/secret"
)

const maxNodes = 30

// Store keeps the user's servers, encrypted at rest (they hold keys).
type Store struct {
	mu   sync.Mutex
	path string
	list []Node
}

// Open loads the saved servers.
func Open(p paths.Paths) (*Store, error) {
	s := &Store{path: filepath.Join(p.Data, "nodes.dat")}
	enc, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	b, err := secret.Unprotect(enc)
	if err != nil {
		return s, err
	}
	var raws []struct{ Name, Raw string }
	if err := json.Unmarshal(b, &raws); err != nil {
		return s, err
	}
	for _, r := range raws {
		if n, err := Parse(r.Raw); err == nil {
			n.Name, n.Proxy["name"] = r.Name, r.Name
			s.list = append(s.list, n)
		}
	}
	return s, nil
}

// List returns the saved servers.
func (s *Store) List() []Node {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Node(nil), s.list...)
}

// reserved names belong to the app's own groups.
func reserved(n string) bool {
	switch n {
	case "Exit", "Smart-Exit", "WARP-Auto", "Nodes-Auto", "Nodes-Fallback", "My-Nodes", "DIRECT", "REJECT":
		return true
	}
	return len(n) >= 5 && n[:5] == "WARP-"
}

// Add parses pasted text and saves what it could read. It returns how many
// were added and one message per entry that was refused.
func (s *Store) Add(text string) (int, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	have := map[string]bool{}
	names := map[string]bool{}
	for _, n := range s.list {
		have[n.Raw], names[n.Name] = true, true
	}
	added := 0
	var bad []string
	list := s.list
	for _, raw := range Split(text) {
		n, err := Parse(raw)
		switch {
		case err != nil:
			bad = append(bad, err.Error())
			continue
		case have[n.Raw]:
			continue
		case len(list) >= maxNodes:
			bad = append(bad, "server limit reached")
			continue
		}
		base := n.Name
		if reserved(base) {
			base = "My " + base
		}
		n.Name = base
		for i := 2; names[n.Name]; i++ {
			n.Name = fmt.Sprintf("%s %d", base, i)
		}
		n.Proxy["name"] = n.Name
		have[n.Raw], names[n.Name] = true, true
		list = append(list, n)
		added++
	}
	if added == 0 {
		if len(bad) == 0 {
			bad = []string{"no server link found"}
		}
		return 0, bad, nil
	}
	return added, bad, s.save(list)
}

// Remove deletes a server by name.
func (s *Store) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keep []Node
	for _, n := range s.list {
		if n.Name != name {
			keep = append(keep, n)
		}
	}
	return s.save(keep)
}

func (s *Store) save(list []Node) error {
	raws := make([]struct{ Name, Raw string }, len(list))
	for i, n := range list {
		raws[i].Name, raws[i].Raw = n.Name, n.Raw
	}
	b, err := json.Marshal(raws)
	if err != nil {
		return err
	}
	enc, err := secret.Protect(b)
	if err != nil {
		return err
	}
	if err := paths.WriteFileAtomic(s.path, enc, 0o600); err != nil {
		return err
	}
	s.list = list
	return nil
}
