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
		{"500 milligrams", "500mg"},
		{"2 grams", "2g"},
		{"100 micrograms", "100mcg"},
		{"25 \u00b5g", "25mcg"},
		{"25 \u03bcg", "25mcg"},
		{"25 ug", "25mcg"},
		{"5 millilitres", "5ml"},
		{"5 milliliters", "5ml"},
		{"1 litre", "1l"},
		{"5000 Units", "5000units"},
		{"1 unit", "1units"},
		{"1000 IU", "1000iu"},
		{"10 lisinopril", "10 lisinopril"},
		{"glucophage 500 milligrams", "metformin 500mg"},
	}
	for _, tt := range tests {
		if got := n.Normalize(tt.in); got != tt.want {
			t.Errorf("Normalize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
