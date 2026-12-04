package detect

import (
	"math"
	"testing"
)

func TestLevenshteinCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"Jose", "Jose", 1.0},
		{"José", "José", 1.0},
		{"José", "Jose", 0.75},
		{"Müller", "Müller", 1.0},
		{"Müller", "Muller", 0.833},
		{"", "", 1.0},
		{"", "abc", 0.0},
		{"5 µg", "5 µg", 1.0},
	}

	l := Levenshtein{}
	for _, c := range cases {
		got := l.Compare(c.a, c.b)
		if math.Abs(got-c.want) > 0.001 {
			t.Errorf("Compare(%q, %q) = %.3f, want %.3f", c.a, c.b, got, c.want)
		}
	}
}
