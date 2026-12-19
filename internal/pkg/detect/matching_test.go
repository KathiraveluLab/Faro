package detect

import (
	"testing"

	"faro/internal/pkg/types"
)

func prepared(name string) PreparedRecord {
	return Prepare(types.Record{Attributes: map[string]string{"patient": "Alice", "name": name}}, NewClinicalNormalizer())
}

func TestFindDoses(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"metformin 500mg", []string{"500mg"}},
		{"metformin 1g", []string{"1000mg"}},
		{"metformin 1,000mg", []string{"1000mg"}},
		{"levothyroxine 0.1mg", []string{"0.1mg"}},
		{"levothyroxine 100mcg", []string{"0.1mg"}},
		{"amoxicillin 500.0mg", []string{"500mg"}},
		{"saline 0.5l", []string{"500ml"}},
		{"heparin 5000units", []string{"5000units"}},
		{"vitamin d 1000iu", []string{"1000iu"}},
		{"aspirin 81mg clopidogrel 75mg", []string{"81mg", "75mg"}},
		{"amoxicillin 250mg/5ml", []string{"250mg", "5ml"}},
		{"metformin", nil},
		{"asap 10", nil},
	} {
		got := findDoses(tc.name)
		if len(got) != len(tc.want) {
			t.Errorf("findDoses(%q) found %d doses, want %v", tc.name, len(got), tc.want)
			continue
		}
		for i := range got {
			if got[i].canonical != tc.want[i] {
				t.Errorf("findDoses(%q)[%d] = %q, want %q", tc.name, i, got[i].canonical, tc.want[i])
			}
		}
	}
}

func TestScoreDoseSpellings(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		match bool
	}{
		// Different strengths with spelled out units used to skip the dose
		// check, so the string measure alone flagged them as duplicates.
		{"Metformin 500 milligrams", "Metformin 850 milligrams", false},
		{"Levothyroxine 100 micrograms", "Levothyroxine 25 micrograms", false},
		{"Fentanyl 25 \u00b5g", "Fentanyl 50 \u00b5g", false},
		{"Heparin 5000 units", "Heparin 500 units", false},
		{"Amoxicillin 2 grams", "Amoxicillin 1 gram", false},
		{"Saline 1 litre", "Saline 500 millilitres", false},
		// The same strength written in another unit or spelling.
		{"Metformin 500 milligrams", "Metformin 500mg", true},
		{"Metformin 1 g", "Metformin 1000 mg", true},
		{"Levothyroxine 100 mcg", "Levothyroxine 0.1 mg", true},
		{"Fentanyl 25 mcg", "Fentanyl 25 \u00b5g", true},
		{"Amoxicillin 500mg", "Amoxicillin 500.0 mg", true},
		{"Metformin 1,000 mg", "Metformin 1000 mg", true},
		{"Saline 1 litre", "Saline 1000 ml", true},
		// Units and IU are not interchangeable for every drug.
		{"Insulin 10 units", "Insulin 10 IU", false},
		// Doses are matched in order.
		{"Aspirin 81mg Clopidogrel 75mg", "Aspirin 75mg Clopidogrel 81mg", false},
		{"Aspirin 81mg Clopidogrel 75mg", "Aspirin 81 milligrams Clopidogrel 75 milligrams", true},
	} {
		score := prepared(tc.a).Score(prepared(tc.b), Levenshtein{})
		if (score > 0.8) != tc.match {
			t.Errorf("%q vs %q: score %.3f, want match %t", tc.a, tc.b, score, tc.match)
		}
	}
}

func TestScoreKeepsNamesWhenDosesAreWrittenAlike(t *testing.T) {
	a, b := prepared("Warfarin 5mg TAB"), prepared("Warfarin 5 mg tablet")
	want := Levenshtein{}.Compare(a.name, b.name)
	if got := a.Score(b, Levenshtein{}); got != want {
		t.Errorf("Score = %v, want %v from the normalized names", got, want)
	}
}

func TestScoreSkipsBlankNames(t *testing.T) {
	missing := Prepare(types.Record{}, NewClinicalNormalizer())
	for _, measure := range []SimilarityMeasure{Levenshtein{}, NewMinHash(128, 3)} {
		for _, name := range []string{"", "  \t", "aspirin"} {
			if got := missing.Score(prepared(name), measure); got != 0 {
				t.Errorf("%s: missing name vs %q scored %v, want 0", measure.Name(), name, got)
			}
		}
	}
}
