package detect

import (
	"regexp"
	"slices"
	"strings"

	"faro/internal/pkg/types"
)

var dosePattern = regexp.MustCompile(`\b[0-9]+(?:\.[0-9]+)?(?:mcg|mg|g|ml|l)\b`)

type PreparedRecord struct {
	name, patient string
	doses         []string
}

// Prepare extracts comparison fields once per record.
func Prepare(r types.Record, norm Normalizer) PreparedRecord {
	name := norm.Normalize(r.Attributes["name"])
	return PreparedRecord{
		name:    name,
		patient: strings.ToLower(strings.TrimSpace(r.Attributes["patient"])),
		doses:   dosePattern.FindAllString(name, -1),
	}
}

func (a PreparedRecord) Score(b PreparedRecord, measure SimilarityMeasure) float64 {
	if a.patient != "" && b.patient != "" && a.patient != b.patient {
		return 0
	}
	if len(a.doses) > 0 && len(b.doses) > 0 && !slices.Equal(a.doses, b.doses) {
		return 0
	}
	return measure.Compare(a.name, b.name)
}
