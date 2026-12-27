package detect

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"faro/internal/pkg/types"
)

// dosePattern finds a dose in normalized text: all the number characters in
// front of one of the short units that ClinicalNormalizer writes. That includes
// numbers that share a unit ("5/325mg", "5-10mg") and "10 000units". A hyphen
// with spaces separates words, as in "er 24 - 500mg".
var dosePattern = regexp.MustCompile(`(\.?\d+(?:[.,]\d+|[–-]\d+|[\s\p{Z}]*/[\s\p{Z}]*\d+|[\s\p{Z}]000)*)((?:mcg|mg|g|ml|l|units|iu|meq|mmol)\b|%)`)

// strengthPattern finds numbers joined by a slash or hyphen, with or without a
// unit, as in "percocet 5/325". Only those are read without a unit: a single
// number can be a count or part of a name.
var strengthPattern = regexp.MustCompile(`\.?\d+(?:[.,]\d+)*(?:(?:[\s\p{Z}]*/[\s\p{Z}]*|[–-])\.?\d+(?:[.,]\d+)*)+`)

// plainNumber matches a number that can only be read one way, unlike "2,5".
var plainNumber = regexp.MustCompile(`^(\d+|[1-9]\d{0,2}(,\d{3})+)?(\.\d+)?$`)

// numberedName matches text whose next number belongs to a name, as in "b12",
// "d3", "coq10" or "omega3".
var numberedName = regexp.MustCompile(`\b([a-z]|coq|mk|omega)$`)

// doseUnits gives the unit that amounts are compared in, and how many places the
// decimal point moves to get there. Units and IU are kept apart because they are
// not the same measure for every drug, and so are mEq and mmol.
var doseUnits = map[string]struct {
	canonical string
	shift     int
}{
	"mcg":   {"mg", -3},
	"mg":    {"mg", 0},
	"g":     {"mg", 3},
	"ml":    {"ml", 0},
	"l":     {"ml", 3},
	"units": {"units", 0},
	"iu":    {"iu", 0},
	"meq":   {"meq", 0},
	"mmol":  {"mmol", 0},
	"%":     {"%", 0},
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
	// strengths holds the numbers of a combination, "5-325" for "5/325" or
	// "5mg/325mg". They are compared when one of the names has no unit.
	strengths string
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
		strengths:     findStrengths(name, doses),
	}
}

func (a PreparedRecord) Score(b PreparedRecord, measure SimilarityMeasure) float64 {
	if a.patient != "" && b.patient != "" && a.patient != b.patient {
		return 0
	}
	if len(a.doses) == 0 || len(b.doses) == 0 {
		if differentStrengths(a.strengths, b.strengths) {
			return 0
		}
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

// findStrengths returns the numbers of a name's doses as they are written, or the
// first joined numbers if it has no doses. A later pair is often a date.
func findStrengths(name string, doses []dose) string {
	if len(doses) == 0 {
		return canonicalDose(strengthPattern.FindString(name), "")
	}
	var numbers []string
	for _, d := range doses {
		amount := strings.TrimRight(d.text, "abcdefghijklmnopqrstuvwxyz%")
		numbers = append(numbers, canonicalDose(amount, ""))
	}
	return strings.Join(numbers, "-")
}

// differentStrengths reports whether two combinations have other numbers. The
// missing units are unknown, and "1/20" can be 1mg/20mcg, so numbers a factor
// 1000 apart, such as "20" and "0.02", count as the same. A comma is only left
// in a number that isn't clear, such as "2,5", so that is not compared.
func differentStrengths(a, b string) bool {
	as, bs := strings.Split(a, "-"), strings.Split(b, "-")
	if len(as) < 2 || len(as) != len(bs) || strings.Contains(a+b, ",") {
		return false
	}
	for i := range as {
		if as[i] != bs[i] && movePoint(as[i], 3) != bs[i] && movePoint(bs[i], 3) != as[i] {
			return true
		}
	}
	return false
}

// findDoses returns the doses in a normalized name, in the order they appear.
func findDoses(name string) []dose {
	var doses []dose
	for _, m := range dosePattern.FindAllStringSubmatchIndex(name, -1) {
		amount, unit := name[m[2]:m[3]], name[m[4]:m[5]]
		if i := strings.IndexAny(amount, ",/–-"); i > 0 && numberedName.MatchString(name[:m[2]]) {
			amount = strings.TrimLeft(amount[i:], ",/–- ") // "b12-500mcg" is 500mcg
		}
		if before, _ := utf8.DecodeLastRuneInString(name[:m[2]]); unicode.IsLetter(before) {
			amount = strings.TrimPrefix(amount, ".") // the dot in "tab.500mg" ends a word
		}
		start := m[3] - len(amount)
		doses = append(doses, dose{
			start:     start,
			end:       m[1],
			text:      name[start:m[1]],
			canonical: canonicalDose(amount, unit),
		})
	}
	return doses
}

// canonicalDose writes an amount in the unit used for its quantity, mass in mg
// and volume in ml, so that equal amounts always give the same text. An amount
// that is not clear stays as written, so it only equals the same text.
func canonicalDose(amount, unit string) string {
	amount = strings.Join(strings.Fields(amount), "")
	numbers := strings.FieldsFunc(amount, func(r rune) bool { return strings.ContainsRune("/–-", r) })
	for i, n := range numbers {
		if !plainNumber.MatchString(n) {
			return amount + unit
		}
		numbers[i] = movePoint(n, doseUnits[unit].shift)
	}
	return strings.Join(numbers, "-") + doseUnits[unit].canonical
}

// movePoint moves the decimal point of a plain number by up to three places and
// drops the zeros that don't count. Unlike a float, it never rounds.
func movePoint(number string, places int) string {
	whole, fraction, _ := strings.Cut(strings.ReplaceAll(number, ",", ""), ".")
	digits := "000" + whole + fraction + "000"
	point := 3 + len(whole) + places
	result := strings.Trim(digits[:point]+"."+digits[point:], "0")
	if result[0] == '.' {
		result = "0" + result
	}
	return strings.TrimSuffix(result, ".")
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
