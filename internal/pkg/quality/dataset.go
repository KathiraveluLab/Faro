// Package quality measures Faro's pair matching on reproducible synthetic records.
package quality

import (
	"fmt"
	"math/rand"

	"faro/internal/pkg/types"
)

const (
	DefaultSeed    int64 = 74
	DefaultRounds        = 16
	DefaultWorkers       = 4
	MaxRounds            = 100
)

type patientRelation int

const (
	samePatient patientRelation = iota
	differentPatient
	unknownPatient
)

type scenario struct {
	name      string
	duplicate bool
	patient   patientRelation
	labels    [][2]string
}

var scenarios = []scenario{
	{"typo", true, samePatient, [][2]string{
		{"omeprazole 20mg", "omeparzole 20 mg"},
		{"prednisone 10mg", "predinsone 10 mg"},
		{"loratadine 10mg", "loratidine 10 mg"},
	}},
	{"unit-spacing", true, samePatient, [][2]string{
		{"naproxen 250mg", " NAPROXEN 250 milligram "},
		{"levothyroxine 50mcg", "Levothyroxine 50 mcg"},
		{"cetirizine 10mg", "Cetirizine  10 mg"},
	}},
	{"abbreviation", true, samePatient, [][2]string{
		{"APAP 325mg", "Acetaminophen 325 milligram"},
		{"HCTZ 12.5mg", "Hydrochlorothiazide 12.5 mg"},
		{"ASA 325mg", "Aspirin 325 mg"},
	}},
	{"brand-generic", true, samePatient, [][2]string{
		{"atorvastatin 10mg", "Lipitor 10 mg"},
		{"lisinopril 20mg", "Prinivil 20 mg"},
		{"amoxicillin 250mg", "Amoxil 250 milligram"},
		{"metformin 850mg tablet", "Glucophage 850 mg tablet"},
	}},
	{"equivalent-units", true, samePatient, [][2]string{
		{"acetaminophen 1000mg", "acetaminophen 1 gram"},
		{"naproxen 500mg", "naproxen 0.5 g"},
		{"levothyroxine 50mcg", "levothyroxine 0.05 mg"},
	}},
	{"different-patient", false, differentPatient, [][2]string{
		{"omeprazole 20mg", "omeprazole 20mg"},
		{"naproxen 250mg", "naproxen 250mg"},
		{"acetaminophen 325mg", "acetaminophen 325mg"},
	}},
	{"different-dose", false, samePatient, [][2]string{
		{"warfarin 2.5mg", "warfarin 5 mg"},
		{"lisinopril 10mg", "lisinopril 20 mg"},
		{"levothyroxine 50mcg", "levothyroxine 75 mcg"},
	}},
	{"different-form", false, samePatient, [][2]string{
		{"omeprazole 20mg tablet", "omeprazole 20mg capsule"},
		{"metformin 500mg IR", "metformin 500mg ER"},
		{"acetaminophen 325mg tablet", "acetaminophen 325mg capsule"},
	}},
	{"missing-patient", false, unknownPatient, [][2]string{
		{"omeprazole 20mg", "omeprazole 20mg"},
		{"cetirizine 10mg", "cetirizine 10mg"},
		{"naproxen 250mg", "naproxen 250mg"},
	}},
}

type pair [2]string

func orderedPair(a, b string) pair {
	if b < a {
		a, b = b, a
	}
	return pair{a, b}
}

// Suite contains synthetic inputs and their ground truth. Only explicitly
// labeled duplicate pairs represent the same record.
type Suite struct {
	seed    int64
	rounds  int
	records []types.Record
	labels  map[pair]int
}

// Generate creates one independently labeled pair per scenario in each round.
func Generate(seed int64, rounds int) (Suite, error) {
	if rounds < 1 || rounds > MaxRounds {
		return Suite{}, fmt.Errorf("rounds must be between 1 and %d", MaxRounds)
	}
	rng := rand.New(rand.NewSource(seed))
	n := rounds * len(scenarios)
	suite := Suite{
		seed:    seed,
		rounds:  rounds,
		records: make([]types.Record, 0, 2*n),
		labels:  make(map[pair]int, n),
	}
	for range rounds {
		for category, scenario := range scenarios {
			text := scenario.labels[rng.Intn(len(scenario.labels))]
			next := len(suite.records)
			patientA := fmt.Sprintf("synthetic-patient-%04d", next)
			patientB := patientA
			switch scenario.patient {
			case differentPatient:
				patientB = fmt.Sprintf("synthetic-patient-%04d", next+1)
			case unknownPatient:
				patientB = ""
			}
			a := syntheticRecord(next, "synthetic-a", patientA, text[0])
			b := syntheticRecord(next+1, "synthetic-b", patientB, text[1])
			suite.records = append(suite.records, a, b)
			suite.labels[orderedPair(a.ID, b.ID)] = category
		}
	}
	rng.Shuffle(len(suite.records), func(i, j int) {
		suite.records[i], suite.records[j] = suite.records[j], suite.records[i]
	})
	return suite, nil
}

func syntheticRecord(index int, source, patient, name string) types.Record {
	return types.Record{
		ID:         fmt.Sprintf("synthetic-%04d", index),
		Source:     source,
		Attributes: map[string]string{"patient": patient, "name": name},
	}
}
