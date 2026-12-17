package detect

import (
	"regexp"
	"strings"
)

var unitRegex = regexp.MustCompile(`(\d+)\s*(milligram|gram|mcg|mg|ml|g|l)\b`)

// Only expand the demo's single-drug labels (brand followed by a dose).
var demoBrands = map[string]string{
	"glucophage": "metformin",
	"prinivil":   "lisinopril",
	"lipitor":    "atorvastatin",
	"amoxil":     "amoxicillin",
	"advil":      "ibuprofen",
}

// ClinicalNormalizer handles medical-specific text normalization.
type ClinicalNormalizer struct {
	acronyms     map[string]string
	acronymRegex *regexp.Regexp
}

func NewClinicalNormalizer() *ClinicalNormalizer {
	acronyms := map[string]string{
		"ASA":  "Aspirin",
		"APAP": "Acetaminophen",
		"HCTZ": "Hydrochlorothiazide",
	}
	keys := make([]string, 0, len(acronyms))
	for k := range acronyms {
		keys = append(keys, regexp.QuoteMeta(k))
	}
	return &ClinicalNormalizer{
		acronyms: acronyms,
		// \b makes sure an acronym only matches as a whole word,
		// so "ASAP" is left alone but "ASA" is expanded.
		acronymRegex: regexp.MustCompile(`\b(` + strings.Join(keys, "|") + `)\b`),
	}
}

func (n *ClinicalNormalizer) Normalize(input string) string {
	// 1. Convert to uppercase for acronym matching, then process
	upper := strings.ToUpper(strings.TrimSpace(input))

	// 2. Expand acronyms (whole words only)
	res := n.acronymRegex.ReplaceAllStringFunc(upper, func(m string) string {
		return strings.ToUpper(n.acronyms[m])
	})

	// 3. Lowercase for general similarity
	res = strings.ToLower(res)

	// 4. Unit normalization (e.g., "10 mg" -> "10mg")
	res = unitRegex.ReplaceAllStringFunc(res, func(m string) string {
		m = strings.ReplaceAll(m, " ", "")
		m = strings.ReplaceAll(m, "milligram", "mg")
		m = strings.ReplaceAll(m, "gram", "g")
		return m
	})

	brand, dose, _ := strings.Cut(res, " ")
	if generic, ok := demoBrands[brand]; ok && dose != "" && dosePattern.FindString(dose) == dose {
		return generic + " " + dose
	}
	return strings.TrimSpace(res)
}
