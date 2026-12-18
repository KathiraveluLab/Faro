package detect

import (
	"fmt"
	"maps"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"faro/internal/pkg/types"
)

const qualitySeed = 74

// Positive variation types and hard-negative types in the labelled set.
const (
	kindUnit       = "unit spacing and case"
	kindAbbrev     = "abbreviation"
	kindTypo       = "one-letter typo"
	kindBrandInMap = "brand in demo map"
	kindBrandNew   = "brand not in map"
	kindNameOrder  = "patient name order"

	kindOtherPatient = "other patient"
	kindOtherDose    = "other dose"
	kindOtherDrug    = "other drug"
	kindLookalike    = "look-alike drug"
)

// kindUnlabelled counts flagged pairs that are in neither truth map.
const kindUnlabelled = "unlabelled"

type patient struct{ first, last string }

func (p patient) String() string { return p.first + " " + p.last }

type drugPair struct{ generic, other string }

var (
	qualityPatients = []patient{
		{"Jane", "Smith"}, {"Raj", "Patel"}, {"Maria", "Garcia"}, {"Wei", "Chen"},
		{"Amina", "Okafor"}, {"Lars", "Nilsson"}, {"Sofia", "Rossi"}, {"Tom", "Becker"},
		{"Yuki", "Tanaka"}, {"Omar", "Haddad"}, {"Ana", "Silva"}, {"Ivan", "Petrov"},
	}
	qualityDoses = map[string][]string{
		"Metformin":           {"500mg", "850mg", "1000mg"},
		"Lisinopril":          {"10mg", "20mg"},
		"Atorvastatin":        {"10mg", "20mg", "40mg"},
		"Amoxicillin":         {"250mg", "500mg"},
		"Ibuprofen":           {"200mg", "400mg"},
		"Omeprazole":          {"20mg", "40mg"},
		"Metoprolol":          {"25mg", "50mg"},
		"Simvastatin":         {"20mg", "40mg"},
		"Amlodipine":          {"5mg", "10mg"},
		"Sertraline":          {"50mg", "100mg"},
		"Furosemide":          {"20mg", "40mg"},
		"Levothyroxine":       {"50mcg", "100mcg"},
		"Aspirin":             {"81mg", "325mg"},
		"Acetaminophen":       {"325mg", "500mg"},
		"Hydrochlorothiazide": {"25mg", "50mg"},
	}
	qualityDrugs = slices.Sorted(maps.Keys(qualityDoses))

	abbreviations  = []drugPair{{"Aspirin", "ASA"}, {"Acetaminophen", "APAP"}, {"Hydrochlorothiazide", "HCTZ"}}
	mappedBrands   = []drugPair{{"Metformin", "Glucophage"}, {"Lisinopril", "Prinivil"}, {"Atorvastatin", "Lipitor"}, {"Amoxicillin", "Amoxil"}, {"Ibuprofen", "Advil"}}
	unmappedBrands = []drugPair{{"Simvastatin", "Zocor"}, {"Amlodipine", "Norvasc"}, {"Sertraline", "Zoloft"}, {"Furosemide", "Lasix"}, {"Levothyroxine", "Synthroid"}}

	// Different drugs with similar names. Two pairs have no real strength in common, so one dose stands in for both.
	lookalikes = []struct {
		a, b  string
		doses []string
	}{
		{"Hydroxyzine", "Hydralazine", []string{"10mg", "25mg", "50mg"}},
		{"Clonidine", "Clonazepam", []string{"0.1mg"}},
		{"Chlorpromazine", "Chlorpropamide", []string{"100mg"}},
		{"Cyclosporine", "Cycloserine", []string{"250mg"}},
	}
)

// labelledSet holds records and the truth about their pairs. Pairs in neither map are unrelated.
type labelledSet struct {
	records   []types.Record
	positives map[[2]string]string // pair -> variation type
	negatives map[[2]string]string // pair -> hard-negative type
}

func pairKey(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

type qualityGen struct {
	rng  *rand.Rand
	used map[string]bool
	set  labelledSet
}

// claim reserves a (patient, drug, dose), so the only true duplicates are the pairs built on purpose.
func (g *qualityGen) claim(p patient, drug, dose string) bool {
	k := p.String() + "|" + drug + "|" + dose
	if g.used[k] {
		return false
	}
	g.used[k] = true
	return true
}

func (g *qualityGen) pick(list []string) string { return list[g.rng.Intn(len(list))] }

func (g *qualityGen) patient() patient { return qualityPatients[g.rng.Intn(len(qualityPatients))] }

func (g *qualityGen) add(truth map[[2]string]string, kind, patientA, nameA, patientB, nameB string) {
	ids := [2]string{}
	for i, r := range [][2]string{{patientA, nameA}, {patientB, nameB}} {
		ids[i] = fmt.Sprintf("Q%03d", len(g.set.records))
		g.set.records = append(g.set.records, types.Record{ID: ids[i], Attributes: map[string]string{"patient": r[0], "name": r[1]}})
	}
	truth[pairKey(ids[0], ids[1])] = kind
}

// cases calls try until it has built n cases.
func (g *qualityGen) cases(n int, try func() bool) {
	for attempts := 0; n > 0; attempts++ {
		if attempts == 1000 {
			panic("labelled set: ran out of unused patient, drug and dose combinations")
		}
		if try() {
			n--
		}
	}
}

// generateLabelled builds 11 pairs of each type: 220 records.
func generateLabelled(seed int64) labelledSet {
	const n = 11
	g := &qualityGen{
		rng:  rand.New(rand.NewSource(seed)),
		used: map[string]bool{},
		set:  labelledSet{positives: map[[2]string]string{}, negatives: map[[2]string]string{}},
	}
	pos, neg := g.set.positives, g.set.negatives

	g.cases(n, func() bool {
		p, drug := g.patient(), g.pick(qualityDrugs)
		dose := g.pick(qualityDoses[drug])
		if !g.claim(p, drug, dose) {
			return false
		}
		i := strings.IndexFunc(dose, func(r rune) bool { return r < '0' || r > '9' })
		g.add(pos, kindUnit, p.String(), drug+" "+dose, p.String(), strings.ToLower(drug)+" "+dose[:i]+" "+dose[i:])
		return true
	})
	for _, c := range []struct {
		kind  string
		pairs []drugPair
	}{{kindAbbrev, abbreviations}, {kindBrandInMap, mappedBrands}, {kindBrandNew, unmappedBrands}} {
		// Take the pairs in turn, so every one of them is in the set.
		next := 0
		g.cases(n, func() bool {
			p, d := g.patient(), c.pairs[next%len(c.pairs)]
			dose := g.pick(qualityDoses[d.generic])
			if !g.claim(p, d.generic, dose) {
				return false
			}
			g.add(pos, c.kind, p.String(), d.generic+" "+dose, p.String(), d.other+" "+dose)
			next++
			return true
		})
	}
	g.cases(n, func() bool {
		p, drug := g.patient(), g.pick(qualityDrugs)
		dose := g.pick(qualityDoses[drug])
		if !g.claim(p, drug, dose) {
			return false
		}
		typo := []byte(drug)
		i := 1 + g.rng.Intn(len(typo)-2)
		typo[i] = 'a' + byte((int(typo[i]-'a')+1+g.rng.Intn(25))%26)
		g.add(pos, kindTypo, p.String(), drug+" "+dose, p.String(), string(typo)+" "+dose)
		return true
	})
	g.cases(n, func() bool {
		p, drug := g.patient(), g.pick(qualityDrugs)
		dose := g.pick(qualityDoses[drug])
		if !g.claim(p, drug, dose) {
			return false
		}
		g.add(pos, kindNameOrder, p.String(), drug+" "+dose, p.last+", "+p.first, drug+" "+dose)
		return true
	})

	g.cases(n, func() bool {
		p, q, drug := g.patient(), g.patient(), g.pick(qualityDrugs)
		dose := g.pick(qualityDoses[drug])
		if p == q || !g.claim(p, drug, dose) || !g.claim(q, drug, dose) {
			return false
		}
		g.add(neg, kindOtherPatient, p.String(), drug+" "+dose, q.String(), drug+" "+dose)
		return true
	})
	g.cases(n, func() bool {
		p, drug := g.patient(), g.pick(qualityDrugs)
		d1, d2 := g.pick(qualityDoses[drug]), g.pick(qualityDoses[drug])
		if d1 == d2 || !g.claim(p, drug, d1) || !g.claim(p, drug, d2) {
			return false
		}
		g.add(neg, kindOtherDose, p.String(), drug+" "+d1, p.String(), drug+" "+d2)
		return true
	})
	g.cases(n, func() bool {
		p, a, b := g.patient(), g.pick(qualityDrugs), g.pick(qualityDrugs)
		dose := g.pick(qualityDoses[a])
		// The same dose keeps the drug name as the only difference.
		if a == b || !slices.Contains(qualityDoses[b], dose) || !g.claim(p, a, dose) || !g.claim(p, b, dose) {
			return false
		}
		g.add(neg, kindOtherDrug, p.String(), a+" "+dose, p.String(), b+" "+dose)
		return true
	})
	next := 0
	g.cases(n, func() bool {
		p, l := g.patient(), lookalikes[next%len(lookalikes)]
		dose := g.pick(l.doses)
		if !g.claim(p, l.a, dose) || !g.claim(p, l.b, dose) {
			return false
		}
		g.add(neg, kindLookalike, p.String(), l.a+" "+dose, p.String(), l.b+" "+dose)
		next++
		return true
	})
	return g.set
}

type quality struct {
	tp, fp, fn   int
	found, total map[string]int // per variation type
	flagged      map[string]int // per hard-negative type, plus kindUnlabelled
}

func (q quality) precision() float64 { return ratio(q.tp, q.tp+q.fp) }
func (q quality) recall() float64    { return ratio(q.tp, q.tp+q.fn) }
func (q quality) f1() float64 {
	p, r := q.precision(), q.recall()
	if p+r == 0 {
		return 0
	}
	return 2 * p * r / (p + r)
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// scorePairs compares flagged pairs with the truth. Order inside a pair doesn't matter.
func scorePairs(set labelledSet, results []types.SimilarityResult) quality {
	q := quality{found: map[string]int{}, total: map[string]int{}, flagged: map[string]int{}}
	for _, kind := range set.positives {
		q.total[kind]++
	}
	for _, r := range results {
		k := pairKey(r.RecordA, r.RecordB)
		if kind, ok := set.positives[k]; ok {
			q.tp++
			q.found[kind]++
			continue
		}
		q.fp++
		kind, ok := set.negatives[k]
		if !ok {
			kind = kindUnlabelled
		}
		q.flagged[kind]++
	}
	q.fn = len(set.positives) - q.tp
	return q
}

func measureQuality(m SimilarityMeasure, set labelledSet) quality {
	return scorePairs(set, NewOrchestrator(m, NewClinicalNormalizer(), 4).Run(set.records))
}

func TestGenerateLabelledIsDeterministic(t *testing.T) {
	a, b := generateLabelled(qualitySeed), generateLabelled(qualitySeed)
	if len(a.records) == 0 || len(a.positives) == 0 || len(a.negatives) == 0 {
		t.Fatalf("empty set: %d records, %d positives, %d negatives", len(a.records), len(a.positives), len(a.negatives))
	}
	if !reflect.DeepEqual(a, b) {
		t.Error("two runs with the same seed produced different sets")
	}
}

func TestScorePairs(t *testing.T) {
	set := labelledSet{
		records: []types.Record{
			{ID: "a", Attributes: map[string]string{"patient": "Jane Smith", "name": "Metformin 500mg"}},
			{ID: "b", Attributes: map[string]string{"patient": "Jane Smith", "name": "metformin 500 mg"}},
			{ID: "c", Attributes: map[string]string{"patient": "Jane Smith", "name": "Metformin 850mg"}},
			{ID: "d", Attributes: map[string]string{"patient": "Jane Smith", "name": "Metfornin 850mg"}},
		},
		positives: map[[2]string]string{pairKey("a", "b"): kindUnit, pairKey("c", "d"): kindTypo},
		negatives: map[[2]string]string{pairKey("a", "c"): kindOtherDose},
	}
	// b/a is a hit in reverse order, c/a is a hard negative, b/d is unlabelled, and c/d is missed.
	q := scorePairs(set, []types.SimilarityResult{
		{RecordA: "b", RecordB: "a"},
		{RecordA: "c", RecordB: "a"},
		{RecordA: "b", RecordB: "d"},
	})

	if q.tp != 1 || q.fp != 2 || q.fn != 1 {
		t.Errorf("tp, fp, fn = %d, %d, %d; want 1, 2, 1", q.tp, q.fp, q.fn)
	}
	if q.found[kindUnit] != 1 || q.found[kindTypo] != 0 || q.total[kindTypo] != 1 {
		t.Errorf("found = %v, total = %v", q.found, q.total)
	}
	if q.flagged[kindOtherDose] != 1 || q.flagged[kindUnlabelled] != 1 {
		t.Errorf("flagged = %v", q.flagged)
	}
	for name, got := range map[string][2]float64{
		"precision": {q.precision(), 1.0 / 3},
		"recall":    {q.recall(), 0.5},
		"f1":        {q.f1(), 0.4},
	} {
		if math.Abs(got[0]-got[1]) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, got[0], got[1])
		}
	}
}

// Add a measure here to put it in the benchmark and the report.
var qualityMeasures = []SimilarityMeasure{Levenshtein{}, NewMinHash(0, 0)}

var (
	positiveKinds = []string{kindUnit, kindAbbrev, kindTypo, kindBrandInMap, kindBrandNew, kindNameOrder}
	negativeKinds = []string{kindOtherPatient, kindOtherDose, kindOtherDrug, kindLookalike}
)

func BenchmarkDetectionQuality(b *testing.B) {
	set := generateLabelled(qualitySeed)
	pairs := len(set.records) * (len(set.records) - 1) / 2
	for _, m := range qualityMeasures {
		b.Run(m.Name(), func(b *testing.B) {
			var q quality
			for i := 0; i < b.N; i++ {
				q = measureQuality(m, set)
			}
			b.ReportMetric(q.precision(), "precision")
			b.ReportMetric(q.recall(), "recall")
			b.ReportMetric(q.f1(), "f1")
			b.ReportMetric(float64(pairs*b.N)/b.Elapsed().Seconds(), "pairs/s")
		})
	}
}

// TestDetectionQualityByCategory logs how each measure does per kind of pair.
// It measures and never fails on low numbers, only on a broken labelled set.
func TestDetectionQualityByCategory(t *testing.T) {
	set := generateLabelled(qualitySeed)
	counts := map[string]int{}
	for _, kind := range set.positives {
		counts[kind]++
	}
	for _, kind := range set.negatives {
		counts[kind]++
	}
	for _, kind := range append(slices.Clone(positiveKinds), negativeKinds...) {
		if counts[kind] == 0 {
			t.Fatalf("labelled set has no %q pairs", kind)
		}
	}

	for _, m := range qualityMeasures {
		q := measureQuality(m, set)
		t.Logf("%s: precision %.2f, recall %.2f, F1 %.2f (TP %d, FP %d, FN %d)", m.Name(), q.precision(), q.recall(), q.f1(), q.tp, q.fp, q.fn)
		for _, kind := range positiveKinds {
			t.Logf("  %-22s found %2d of %d", kind, q.found[kind], q.total[kind])
		}
		for _, kind := range append(slices.Clone(negativeKinds), kindUnlabelled) {
			t.Logf("  %-22s flagged %d", kind, q.flagged[kind])
		}
	}
}
