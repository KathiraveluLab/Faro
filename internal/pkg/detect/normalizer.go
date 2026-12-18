package detect

import (
	"regexp"
	"strings"
)

// unitRegex finds a number followed by a unit. Longer spellings come first so
// that "milligrams" is not cut short at "milligram" or "mg".
var unitRegex = regexp.MustCompile(`(\d+)\s*(micrograms?|milligrams?|millilit(?:er|re)s?|lit(?:er|re)s?|grams?|units?|mcg|\x{00B5}g|\x{03BC}g|ug|mg|ml|iu|g|l)\b`)

// unitNames maps every spelling unitRegex accepts to the short form that
// dosePattern reads. Without it, doses such as "500 milligrams" kept their
// long spelling and the dose check never saw them. Both the micro sign
// (U+00B5) and the Greek mu (U+03BC) are listed, since case folding turns
// one into the other.
var unitNames = map[string]string{
	"microgram": "mcg", "micrograms": "mcg", "\u00b5g": "mcg", "\u03bcg": "mcg", "ug": "mcg", "mcg": "mcg",
	"milligram": "mg", "milligrams": "mg", "mg": "mg",
	"gram": "g", "grams": "g", "g": "g",
	"milliliter": "ml", "milliliters": "ml", "millilitre": "ml", "millilitres": "ml", "ml": "ml",
	"liter": "l", "liters": "l", "litre": "l", "litres": "l", "l": "l",
	"unit": "units", "units": "units",
	"iu": "iu",
}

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

	// 4. Unit normalization (e.g., "10 mg" -> "10mg", "500 milligrams" -> "500mg")
	res = unitRegex.ReplaceAllStringFunc(res, func(m string) string {
		parts := unitRegex.FindStringSubmatch(m)
		return parts[1] + unitNames[parts[2]]
	})

	brand, dose, _ := strings.Cut(res, " ")
	if generic, ok := demoBrands[brand]; ok && dose != "" && dosePattern.FindString(dose) == dose {
		return generic + " " + dose
	}
	return strings.TrimSpace(res)
}
