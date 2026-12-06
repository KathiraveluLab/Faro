package detect

import (
	"fmt"
	"testing"
)

func TestLSHEdgeCases(t *testing.T) {
	t.Run("identical names collide", func(t *testing.T) {
		for _, name := range []string{"aspirin 81mg tab", "ab", "x", "é"} {
			idx := NewLSH()
			idx.Add("a", name)
			if got := idx.Add("b", name); len(got) != 1 || got[0] != "a" {
				t.Errorf("Add(%q) = %q, want [a]", name, got)
			}
		}
	})

	t.Run("empty name never matches", func(t *testing.T) {
		idx := NewLSH()
		if got := idx.Add("a", ""); len(got) != 0 {
			t.Errorf("first empty Add = %q, want none", got)
		}
		if got := idx.Add("b", ""); len(got) != 0 {
			t.Errorf("second empty Add = %q, want none", got)
		}
	})

	t.Run("own ID is never returned", func(t *testing.T) {
		idx := NewLSH()
		idx.Add("a", "metformin 500mg tab")
		if got := idx.Add("a", "metformin 500mg tab"); len(got) != 0 {
			t.Errorf("re-adding a = %q, want none", got)
		}
	})

	t.Run("no duplicate IDs", func(t *testing.T) {
		idx := NewLSH()
		for i := range 5 {
			idx.Add(fmt.Sprint(i), "lisinopril 10mg tab")
		}
		got := idx.Add("new", "lisinopril 10mg tab")
		seen := map[string]bool{}
		for _, id := range got {
			if seen[id] {
				t.Errorf("ID %q returned twice in %q", id, got)
			}
			seen[id] = true
		}
		if len(got) != 5 {
			t.Errorf("got %d IDs, want 5", len(got))
		}
	})
}
