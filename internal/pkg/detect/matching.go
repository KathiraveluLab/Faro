package detect

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"faro/internal/pkg/types"
)

// dosePattern finds a dose in normalized text: an amount, optionally with
// thousands separators or a decimal part, followed by one of the short units
// that ClinicalNormalizer writes.
var dosePattern = regexp.MustCompile(`\b(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?(mcg|mg|g|ml|l|units|iu)\b`)

// doseUnits gives the quantity each unit measures and its size in the
// smallest unit of that quantity (micrograms, millilitres). Units and IU are
// kept apart because they are not the same measure for every drug.
var doseUnits = map[string]struct {
	quantity string
	scale    float64
}{
	"mcg":   {"mass", 1},
	"mg":    {"mass", 1e3},
	"g":     {"mass", 1e6},
	"ml":    {"volume", 1},
	"l":     {"volume", 1e3},
	"units": {"units", 1},
	"iu":    {"iu", 1},
}

// dose is one dose found in a normalized name.
type dose struct {
	start, end int    // position in the normalized name
	text       string // as written, e.g. "1g"
	canonical  string // the same amount in one spelling, e.g. "1000mg"
}

type PreparedRecord struct {
	name, patient string
	// canonicalName is name with every dose in its canonical spelling.
	canonicalName string
	doses         []dose
}

// Prepare extracts comparison fields once per record.
func Prepare(r types.Record, norm Normalizer) PreparedRecord {
	name := norm.Normalize(r.Attributes["name"])
	doses := findDoses(name)
	return PreparedRecord{
		name:          name,
		patient:       strings.ToLower(strings.TrimSpace(r.Attributes["patient"])),
		canonicalName: canonicalize(name, doses),
		doses:         doses,
	}
}

func (a PreparedRecord) Score(b PreparedRecord, measure SimilarityMeasure) float64 {
	if a.name == "" || b.name == "" {
		return 0
	}
	if a.patient != "" && b.patient != "" && a.patient != b.patient {
		return 0
	}
	if len(a.doses) == 0 || len(b.doses) == 0 {
		return measure.Compare(a.name, b.name)
	}
	// Doses are compared in order, so "a 10mg b 20mg" and "a 20mg b 10mg"
	// stay apart even though they hold the same amounts.
	if len(a.doses) != len(b.doses) {
		return 0
	}
	sameText := true
	for i := range a.doses {
		if a.doses[i].canonical != b.doses[i].canonical {
			return 0
		}
		sameText = sameText && a.doses[i].text == b.doses[i].text
	}
	if sameText {
		return measure.Compare(a.name, b.name)
	}
	// Same amounts written differently, such as "1g" and "1000mg": compare
	// with both written the same way so the spelling does not lower the score.
	return measure.Compare(a.canonicalName, b.canonicalName)
}

// findDoses returns the doses in a normalized name, in the order they appear.
func findDoses(name string) []dose {
	var doses []dose
	for _, m := range dosePattern.FindAllStringSubmatchIndex(name, -1) {
		whole := strings.ReplaceAll(name[m[2]:m[3]], ",", "")
		fraction := ""
		if m[4] >= 0 {
			fraction = name[m[4]:m[5]]
		}
		amount, err := strconv.ParseFloat(whole+fraction, 64)
		if err != nil {
			continue
		}
		doses = append(doses, dose{
			start:     m[0],
			end:       m[1],
			text:      name[m[0]:m[1]],
			canonical: canonicalDose(amount, name[m[6]:m[7]]),
		})
	}
	return doses
}

// canonicalDose writes an amount in the unit used for its quantity, mass in
// mg and volume in ml, so that equal amounts always give the same text.
func canonicalDose(amount float64, unit string) string {
	u := doseUnits[unit]
	value, suffix := amount*u.scale, unit
	switch u.quantity {
	case "mass":
		value, suffix = value/1e3, "mg"
	case "volume":
		suffix = "ml"
	}
	// Round away floating point noise such as 0.1 * 1000 = 100.00000000000001.
	value = math.Round(value*1e6) / 1e6
	return strconv.FormatFloat(value, 'f', -1, 64) + suffix
}

// canonicalize rewrites each dose in name in its canonical spelling.
func canonicalize(name string, doses []dose) string {
	if len(doses) == 0 {
		return name
	}
	var b strings.Builder
	last := 0
	for _, d := range doses {
		b.WriteString(name[last:d.start])
		b.WriteString(d.canonical)
		last = d.end
	}
	b.WriteString(name[last:])
	return b.String()
}
