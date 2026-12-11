package detect

import "testing"

func TestClinicalNormalizerNormalize(t *testing.T) {
	n := NewClinicalNormalizer()
	tests := []struct {
		in   string
		want string
	}{
		{"10 gram", "10g"},
		{"10 g", "10g"},
		{"10 mg", "10mg"},
		{"10 mcg", "10mcg"},
		{"10 ml", "10ml"},
		{"10 milligram", "10mg"},
		{"take asa 100 mg", "take aspirin 100mg"},
		{"ASAP", "asap"},
	}
	for _, tt := range tests {
		if got := n.Normalize(tt.in); got != tt.want {
			t.Errorf("Normalize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
