package detect

import (
	"fmt"
	"strings"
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
		{"warfarin .5mg", []string{"0.5mg"}},
		{"warfarin 0.0mg", []string{"0mg"}},
		{"warfarin 1,000.50mg", []string{"1000.5mg"}},
		{"warfarin 9007199254740993mcg", []string{"9007199254740.993mg"}},
		{"warfarin 0.0000001mcg", []string{"0.0000000001mg"}},
		{"heparin 1,000,000units", []string{"1000000units"}},
		{"heparin 10 000units", []string{"10000units"}},
		{"heparin 1\u00a0000 000units", []string{"1000000units"}},
		{"potassium 20meq/15ml", []string{"20meq", "15ml"}},
		{"sodium 10mmol", []string{"10mmol"}},
		{"dextrose 5% 1l", []string{"5%", "1000ml"}},
		// Numbers that share a unit.
		{"oxycodone 5/325mg", []string{"5mg", "325mg"}},
		{"oxycodone 5.0 / 325mg", []string{"5mg", "325mg"}},
		{"carbidopa 12.5-50-200mg", []string{"12.5mg", "50mg", "200mg"}},
		{"morphine 0.5\u20131g", []string{"500mg", "1000mg"}},
		// Numbers that can be read in more than one way stay as written.
		{"warfarin 2,5mg", []string{"2,5mg"}},
		{"warfarin 2,5g", []string{"2,5g"}},
		{"digoxin 0,125mg", []string{"0,125mg"}},
		{"warfarin 1.2.5mg", []string{"1.2.5mg"}},
		// The first number can belong to the name or a date.
		{"vitamin b12 500mcg", []string{"0.5mg"}},
		{"vitamin b12-500mcg", []string{"0.5mg"}},
		{"vitamin b12\u2013500mcg", []string{"0.5mg"}},
		{"coq10-100mg", []string{"100mg"}},
		{"vitamin mk7-100mcg", []string{"0.1mg"}},
		{"omega3/500mg", []string{"500mg"}},
		{"heparin-1,000units", []string{"1000units"}},
		{"heparin1,000units", []string{"1000units"}},
		{"vitamin d-1,000iu", []string{"1000iu"}},
		{"augmentin-875/125mg", []string{"875mg", "125mg"}},
		{"warfarin-.5mg", []string{"0.5mg"}},
		{"warfarin-2,5mg", []string{"2,5mg"}},
		{"vitamin d3,1000iu", []string{"1000iu"}},
		{"metformin er 24 - 500mg", []string{"500mg"}},
		{"warfarin 2024-12-25 500mg", []string{"500mg"}},
		{"warfarin5mg", []string{"5mg"}},
		{"tab.500mg", []string{"500mg"}},
		{"aspirin,81mg", []string{"81mg"}},
		{"percocet 5mg/325", []string{"5mg", "325"}},
		{"percocet 5+325mg", []string{"5mg", "325mg"}},
		{"percocet 5/325 exp 01/26", []string{"5", "325"}},
		{"percocet 5mg/325mg exp 01/26", []string{"5mg", "325mg"}},
		{"nicotine 21mg/24hr", []string{"21mg", "24"}},
		{"metoprolol 25mg/2x daily", []string{"25mg"}},
		{"insulin 70/30 100units/ml", []string{"70", "30", "100units"}},
		{"vitamin b12+500mcg", []string{"0.5mg"}},
		{"vitamin d5mg/5ml", []string{"5mg", "5ml"}},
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

func TestScoreSeparatesDifferentDoses(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"Warfarin .5 mg", "Warfarin 5 mg", false},
		{"Warfarin .5 mg", "Warfarin 0.5 mg", true},
		{"Digoxin 0,125 mg", "Digoxin 125 mg", false},
		{"Warfarin 2,5 mg", "Warfarin 5 mg", false},
		{"Warfarin 2,5 mg", "warfarin 2,5mg", true},
		{"Potassium chloride 10 mEq", "Potassium chloride 20 mEq", false},
		{"Potassium chloride 10 mEq", "Potassium chloride 10 mmol", false},
		{"Potassium chloride 10 mEq", "Potassium chloride 10 milliequivalents", true},
		{"Hydrocortisone cream 1%", "Hydrocortisone cream 2.5%", false},
		{"Insulin glargine 10 U", "Insulin glargine 100 U", false},
		{"Insulin glargine 10 U", "Insulin glargine 10 units", true},
		{"Vitamin D 1000 I.U.", "Vitamin D 5000 I.U.", false},
		{"Vitamin D 1000 I.U.", "Vitamin D 1,000 IU", true},
		{"Heparin 10000 UNT/ML", "Heparin 40000 UNT/ML", false},
		{"Heparin 10 000 units", "Heparin 5 000 units", false},
		{"Heparin 10 000 units", "Heparin 10,000 units", true},
		{"Oxycodone/acetaminophen 5/325 mg", "Oxycodone/acetaminophen 10/325 mg", false},
		{"Augmentin 875/125 mg", "Augmentin 875-125 mg", true},
		{"Morphine 5-10 mg", "Morphine 10 mg", false},
		{"Vitamin B12-500 mcg", "Vitamin B12 500 mcg", true},
		{"Heparin-1,000 units", "Heparin 1000 units", true},
		// Numbers joined by a slash are compared without a unit too.
		{"Percocet 5/325", "Percocet 10/325", false},
		{"Percocet 5/325", "Percocet 10/325 mg", false},
		{"Percocet 5/325", "Percocet 5/325 mg", true},
		{"Percocet 5.0/325 tablet", "Percocet 5 / 325 tablet", true},
		{"Trelegy 100/62.5/25", "Trelegy 200/62.5/25", false},
		{"Suboxone 2/.5", "Suboxone 2/0.5", true},
		{"Percocet 5/325 tablet", "Percocet 10mg/325mg tablet", false},
		{"Percocet 5/325 tablet", "Percocet 5mg/325mg tablet", true},
		{"Percocet 5/325 tablet exp 01/26", "Percocet 5/325 tablet exp 02/26", true},
		{"Trelegy 100/62.5/25", "Trelegy 100/62.5/25 mcg", true},
		{"Trelegy 100/62.5/25", "Trelegy 200/62.5/25 mcg", false},
		{"Sitagliptin/Metformin 50/1000 extended release", "Sitagliptin/Metformin 50 mg/1 g extended release", true},
		{"Sitagliptin/Metformin 50/500 extended release", "Sitagliptin/Metformin 50 mg/1 g extended release", false},
		{"Norethindrone/Ethinyl Estradiol 1/20 tablet", "Norethindrone/Ethinyl Estradiol 1 mg/0.02 mg tablet", true},
		{"Norethindrone/Ethinyl Estradiol 1/35 tablet", "Norethindrone/Ethinyl Estradiol 1 mg/0.02 mg tablet", false},
		{"Percocet 5/325 tablet", "Percocet 10-325 tablet", false},
		{"Percocet 5/325 tablet", "Percocet 5-325 tablet", true},
		{"Percocet 2,5/325 tablet", "Percocet 2.5/325 tablet", true},
		{"Percocet 2,5-325 tablet", "Percocet 2.5-325 tablet", true},
		{"Lisinopril/Hydrochlorothiazide 20-12,5 tablet", "Lisinopril/Hydrochlorothiazide 20-12.5 tablet", true},
		{"Calcium/Vitamin D 1,000/400 tablet", "Calcium/Vitamin D 1000/400 tablet", true},
		{"Calcium/Vitamin D 1,000/400 tablet", "Calcium/Vitamin D 1200/400 tablet", false},
		{"Tylenol 3", "Tylenol #3", true},
		// A number that shares a later unit, or has none.
		{"Amoxicillin 250/5 ml", "Amoxicillin 250 mg/5 ml", true},
		{"Amoxicillin 125/5 ml", "Amoxicillin 250 mg/5 ml", false},
		{"Loestrin 1/20 mcg", "Loestrin 1 mg/20 mcg", true},
		{"Fioricet 50 mg/325/40", "Fioricet 50/325/40 mg", true},
		{"Fioricet 50 mg/325/40", "Fioricet 50/300/40 mg", false},
		{"Nicotine 21 mg/24 hr", "Nicotine 21mg/24hr", true},
		{"Nicotine 21 mg/24 hr", "Nicotine 14 mg/24 hr", false},
		{"Metoprolol 25mg-30 tablets", "Metoprolol 25mg-90 tablets", true},
		{"Metoprolol 25mg-30 tablets", "Metoprolol 50mg-30 tablets", false},
		{"Metoprolol 25mg/30 tablets", "Metoprolol 25mg/90 tablets", true},
		{"Percocet 5mg/325mg", "Percocet 5mg", false},
		{"Nicotine 21 mg/24hr", "Nicotine 21 mg/16hr", false},
		{"Nicotine transdermal patch 21 mg/24hr", "Nicotine transdermal patch 21 mg", true},
		{"Fioricet 50mg-325-40mg", "Fioricet 50mg-300-40mg", false},
		{"Fioricet 50mg-325-40mg", "Fioricet 50/325/40 mg", true},
		{"Oxycodone/acetaminophen 5/325 tablet", "Oxycodone/acetaminophen 10/325mg-30 tablet", false},
		{"Oxycodone/acetaminophen 5/325 tablet", "Oxycodone/acetaminophen 5/325mg-30 tablet", true},
		{"Percocet 5/325", "Percocet 5mg/325mg tab", true},
		// The parts of a mixture, next to its concentration.
		{"Insulin Mix 70/30 100 units/ml", "Insulin Mix 50/50 100 units/ml", false},
		{"Insulin Mix 70/30 100 units/ml", "Insulin Mix 70-30 100 U/mL", true},
		// One percent is 10mg in each ml.
		{"Ofloxacin 0.3 % ophthalmic solution", "Ofloxacin 3 mg/ml ophthalmic solution", true},
		{"Ofloxacin 0.3 % ophthalmic solution", "Ofloxacin 0.3 mg/ml ophthalmic solution", false},
		{"Ofloxacin 0.3 % ophthalmic solution", "Ofloxacin 3 mg ophthalmic solution", false},
		{"Fluocinolone 0.01% topical solution", "Fluocinolone 100 mcg / ml topical solution", true},
		{"Piperonyl butoxide 4% / pyrethrins 0.33% shampoo", "Piperonyl butoxide 40 mg/ml / pyrethrins 3.3 mg/ml shampoo", true},
		{"Piperonyl butoxide 4% / pyrethrins 0.33% shampoo", "Piperonyl butoxide 40 mg/ml / pyrethrins 33 mg/ml shampoo", false},
		// Amounts used to be rounded to the same number.
		{"Warfarin 9007199254740993 mg", "Warfarin 9007199254740992 mg", false},
		{"Warfarin 0.0000004 mg", "Warfarin 0.0000001 mg", false},
		{"Warfarin 1" + strings.Repeat("0", 400) + " mg", "Warfarin 2" + strings.Repeat("0", 400) + " mg", false},
		// These differences are not in the dose.
		{"Metoprolol 25mg 30 tablets", "Metoprolol 25mg 90 tablets", true},
		{"Hydrochlorothiazide", "Hydrochlorothiazide 5mg", true},
	} {
		score := prepared(tc.a).Score(prepared(tc.b), Levenshtein{})
		if (score > 0.8) != tc.same {
			t.Errorf("%q vs %q: score %.3f, want match %t", tc.a, tc.b, score, tc.same)
		}
		if back := prepared(tc.b).Score(prepared(tc.a), Levenshtein{}); back != score {
			t.Errorf("%q vs %q: score %.3f, but %.3f the other way", tc.a, tc.b, score, back)
		}
	}
}

// Every way to write a combination has to match every other way, and only when
// the amounts are the same.
func TestScoreCombinationSpellings(t *testing.T) {
	spellings := []string{
		"%s/%s", "%s-%s", "%s / %s", "%s/%s mg", "%s/%smg", "%s-%s mg", "%s / %s mg", "%s+%s mg",
		"%s mg/%s mg", "%smg/%smg", "%s mg / %s mg", "%smg-%smg", "%s mg - %s mg", "%s mg + %s mg",
		"%s mg and %s mg", "%s mg, %s mg", "%s milligrams/%s milligrams", "%s.0 mg/%s mg",
		"%s mg/%s", "%smg / %s",
	}
	for _, x := range spellings {
		for _, y := range spellings {
			for _, tc := range []struct {
				first, second string
				same          bool
			}{{"5", "325", true}, {"10", "325", false}, {"5", "500", false}, {"325", "5", false}} {
				a := "Percocet " + fmt.Sprintf(x, "5", "325")
				b := "Percocet " + fmt.Sprintf(y, tc.first, tc.second)
				if score := prepared(a).Score(prepared(b), Levenshtein{}); (score > 0.8) != tc.same || !tc.same && score != 0 {
					t.Errorf("%q vs %q: score %.3f, want match %t", a, b, score, tc.same)
				}
			}
		}
	}
}

func TestPrepareCanonicalName(t *testing.T) {
	for in, want := range map[string]string{
		"Vitamin B12\u2013500 mcg daily":   "vitamin b12\u20130.5mg daily",
		"Heparin 10\u00a0000 units/ml":     "heparin 10000units/ml",
		"Oxycodone .5 / 325.0 mg, 1 g Tab": "oxycodone 0.5mg-325mg-1000mg tab",
	} {
		if got := prepared(in).canonicalName; got != want {
			t.Errorf("canonical name of %q = %q, want %q", in, got, want)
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

func TestScoreSkipsPlaceholderNames(t *testing.T) {
	for _, measure := range []SimilarityMeasure{Levenshtein{}, NewMinHash(128, 3)} {
		for _, name := range []string{"N/A", " n/a ", "UNKNOWN", " Unknown ", "NA", "None", " null "} {
			a := prepared(name)
			if got := a.Score(a, measure); got != 0 {
				t.Errorf("%s: %q scored %v, want 0", measure.Name(), name, got)
			}
		}
		for _, name := range []string{"N/A 10 mg", "Unknown 10 mg"} {
			valid := prepared(name)
			if got := valid.Score(valid, measure); got != 1 {
				t.Errorf("%s: %q scored %v, want 1", measure.Name(), name, got)
			}
		}
	}
}
