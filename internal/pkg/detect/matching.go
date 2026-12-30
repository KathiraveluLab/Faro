package detect

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"faro/internal/pkg/types"
)

const (
	numberPattern = `\.?\d+(?:[.,]\d+|[\s\p{Z}]000)*` // also ".5" and "10 000"
	unitPattern   = `(?:mcg|mg|g|ml|l|units|iu|meq|mmol)\b|%`
	partPattern   = `(` + numberPattern + `)(` + unitPattern + `)?`
)

// dosePattern finds one number with one of the short units that
// ClinicalNormalizer writes.
var dosePattern = regexp.MustCompile(numberPattern + `(?:` + unitPattern + `)`)

// joinedPattern finds a number, or numbers joined as in "5/325mg", "5mg/325mg"
// or "5+325mg", each with or without a unit. A hyphen with spaces separates
// words, as in "er 24 - 500mg".
var joinedPattern = regexp.MustCompile(partPattern + `(?:(?:[\s\p{Z}]*[/+][\s\p{Z}]*|[–-])` + partPattern + `)*`)

var numberAndUnit = regexp.MustCompile(partPattern)

// onlySeparator matches text between two doses that holds no other word.
var onlySeparator = regexp.MustCompile(`^[\s\p{Z}]*(?:[/+,&–-]|and)?[\s\p{Z}]*$`)

// countWord follows a number of pieces, and hours the time a patch works. A
// single "tablet" can also follow a strength, as in "5mg/325 tablet".
var (
	countWord = regexp.MustCompile(`^[\s\p{Z}-]*(?:tablets|tabs|capsules|caps|pills|patches|count|ct|pack)\b`)
	hours     = regexp.MustCompile(`^(?:h|hrs?|hours?)\b`)
)

// perMl follows a mass that is dissolved in each ml, as in "3mg/ml".
var perMl = regexp.MustCompile(`^[\s\p{Z}]*/[\s\p{Z}]*ml\b`)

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

// dose is one number of a normalized name with its unit.
type dose struct {
	start, end int    // position in the normalized name
	text       string // as written, e.g. "1g"
	number     string // the number in one spelling, without the unit
	canonical  string // the same amount in one spelling, e.g. "1000mg"
	// unit is empty in "5/325", and for the 325 of "5mg/325".
	unit string
	// shared is set for a number that gets its unit from a later one, such as
	// the 5 in "5/325mg".
	shared bool
	// maybeCount is set for the 30 of "25mg-30 tablets", which can also be the
	// strength of a second ingredient.
	maybeCount bool
	// perMlEnd is where the "/ml" of "3mg/ml" ends, or 0 without one.
	perMlEnd int
}

type PreparedRecord struct {
	name, patient string
	// canonicalName is name with every dose in its canonical spelling.
	canonicalName string
	doses         []dose
}

func isPlaceholder(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "n/a", "na", "none", "null", "unknown":
		return true
	}
	return false
}

// Prepare extracts comparison fields once per record.
func Prepare(r types.Record, norm Normalizer) PreparedRecord {
	rawName := r.Attributes["name"]
	if isPlaceholder(rawName) {
		rawName = ""
	}
	name := norm.Normalize(rawName)
	doses := findDoses(name)
	patient := strings.ToLower(strings.TrimSpace(r.Attributes["patient"]))
	if isPlaceholder(patient) {
		patient = ""
	}
	return PreparedRecord{
		name:          name,
		patient:       patient,
		canonicalName: rewriteDoses(name, doses, doses),
		doses:         doses,
	}
}

// PatientUnknown reports whether a or b has no patient.
func (a PreparedRecord) PatientUnknown(b PreparedRecord) bool {
	return a.patient == "" || b.patient == ""
}

func (a PreparedRecord) Score(b PreparedRecord, measure SimilarityMeasure) float64 {
	if a.name == "" || b.name == "" {
		return 0
	}
	if a.patient != "" && b.patient != "" && a.patient != b.patient {
		return 0
	}
	x, y := a.doses, b.doses
	if len(x) == 0 || len(y) == 0 {
		return measure.Compare(a.name, b.name)
	}
	if !hasUnit(x) || !hasUnit(y) {
		if len(x) != len(y) {
			x, y = filter(x, isNoCount), filter(y, isNoCount)
		}
		if len(x) != len(y) || hasUnclearNumber(x) || hasUnclearNumber(y) {
			return measure.Compare(a.name, b.name)
		}
	} else if len(x) != len(y) {
		// "5mg/325" may leave out a unit, but it can also be "21mg/24 hours".
		x, y = filter(x, func(d dose) bool { return d.unit != "" }), filter(y, func(d dose) bool { return d.unit != "" })
	} else if len(filter(x, isNoCount)) == len(filter(y, isNoCount)) {
		x, y = filter(x, isNoCount), filter(y, isNoCount)
	}
	// Doses are compared in order, so "a 10mg b 20mg" and "a 20mg b 10mg"
	// stay apart even though they hold the same amounts.
	if len(x) != len(y) {
		return 0
	}
	sameCanonical := len(x) == len(a.doses) && len(y) == len(b.doses)
	for i := range x {
		if !sameAmount(x[i], y[i]) {
			return 0
		}
		sameCanonical = sameCanonical && x[i].canonical == y[i].canonical
	}
	if len(x) == 1 && x[0].text == y[0].text {
		return measure.Compare(a.name, b.name)
	}
	// Same amounts written differently, such as "1g" and "1000mg": compare
	// with both written the same way so the spelling does not lower the score.
	if sameCanonical {
		return measure.Compare(a.canonicalName, b.canonicalName)
	}
	common := make([]dose, len(x))
	x, y = slices.Clone(x), slices.Clone(y)
	for i := range x {
		common[i] = clearer(x[i], y[i])
		// Replace all of "3mg/ml" when the other record says "0.3%".
		if isPercentOf(x[i], y[i]) {
			y[i].end = y[i].perMlEnd
		} else if isPercentOf(y[i], x[i]) {
			x[i].end = x[i].perMlEnd
		}
	}
	return measure.Compare(rewriteDoses(a.name, x, common), rewriteDoses(b.name, y, common))
}

// clearer returns the dose that says more about its unit. It doesn't depend on
// the order, so that a and b score the same as b and a.
func clearer(a, b dose) dose {
	rank := func(d dose) int {
		switch {
		case d.unit == "":
			return 0
		case d.shared:
			return 1
		}
		return 2
	}
	if c := cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.canonical, b.canonical)); c > 0 {
		return a
	}
	return b
}

// sameAmount reports whether two doses can be the same amount.
func sameAmount(a, b dose) bool {
	if a.canonical == b.canonical || isPercentOf(a, b) || isPercentOf(b, a) {
		return true
	}
	if a.unit == "" || b.unit == "" {
		// The missing unit is unknown, and "1/20" can be 1mg/20mcg, so numbers a
		// factor 1000 apart, such as "20" and "0.02", count as the same.
		return a.number == b.number || isThousandTimes(a.number, b.number) || isThousandTimes(b.number, a.number)
	}
	// The 250 in "250/5ml" isn't in ml, so a shared unit isn't certain.
	return a.shared != b.shared && a.number == b.number
}

// isPercentOf reports whether a is the strength of b in percent, as in "0.3%" and
// "3mg/ml". One percent is 10mg in each ml.
func isPercentOf(a, b dose) bool {
	return a.unit == "%" && b.perMlEnd > 0 && plainNumber.MatchString(a.number) && movePoint(a.number, 1)+"mg" == b.canonical
}

func isThousandTimes(a, b string) bool {
	return plainNumber.MatchString(b) && movePoint(b, 3) == a
}

func hasUnit(doses []dose) bool {
	return slices.ContainsFunc(doses, func(d dose) bool { return d.unit != "" })
}

// hasUnclearNumber reports a number such as "2,5", which keeps its comma.
func hasUnclearNumber(doses []dose) bool {
	return slices.ContainsFunc(doses, func(d dose) bool { return strings.Contains(d.number, ",") })
}

func isNoCount(d dose) bool { return !d.maybeCount }

func filter(doses []dose, keep func(dose) bool) []dose {
	var kept []dose
	for _, d := range doses {
		if keep(d) {
			kept = append(kept, d)
		}
	}
	return kept
}

// findDoses returns the doses in a normalized name, in the order they appear. A
// name without any unit gives its first joined numbers, as in "percocet 5/325":
// a later pair is often a date, and a single number can be a count or part of
// the name.
func findDoses(name string) []dose {
	var doses, withoutUnit []dose
	for pos := 0; pos < len(name); {
		m := joinedPattern.FindStringIndex(name[pos:])
		if m == nil {
			break
		}
		start, end := pos+m[0], pos+m[1]
		if i := strings.IndexAny(name[start:end], ",/+–-"); i > 0 && !strings.ContainsAny(name[start:start+i], "abcdefghijklmnopqrstuvwxyz%") &&
			numberedName.MatchString(name[max(0, start-8):start]) {
			pos = start + i + 1 // "b12-500mcg" is 500mcg
			continue
		}
		if before, _ := utf8.DecodeLastRuneInString(name[:start]); unicode.IsLetter(before) && name[start] == '.' {
			start++ // the dot in "tab.500mg" ends a word
		}
		pos = end
		found := splitDoses(name, start, end)
		if hasUnit(found) || isMixture(found) {
			doses = append(doses, found...)
		} else if len(found) > 1 && withoutUnit == nil {
			withoutUnit = found
		}
	}
	if doses == nil {
		return withoutUnit
	}
	return doses
}

// isMixture reports the two parts of 100 in a name such as "insulin 70/30".
func isMixture(doses []dose) bool {
	if len(doses) != 2 {
		return false
	}
	a, errA := strconv.Atoi(doses[0].number)
	b, errB := strconv.Atoi(doses[1].number)
	return errA == nil && errB == nil && a+b == 100
}

// splitDoses returns each number of the joined numbers in name[start:end].
func splitDoses(name string, start, end int) []dose {
	var doses []dose
	lastUnit := -1
	for i, m := range numberAndUnit.FindAllStringSubmatchIndex(name[start:end], -1) {
		d := dose{start: start + m[0], end: start + m[1], number: strings.Join(strings.Fields(name[start+m[2]:start+m[3]]), "")}
		if m[4] >= 0 {
			d.unit = name[start+m[4] : start+m[5]]
			for j := lastUnit + 1; j < i; j++ {
				doses[j].unit, doses[j].shared, doses[j].maybeCount = d.unit, true, false
			}
			lastUnit = i
		} else if lastUnit >= 0 {
			d.maybeCount = !strings.Contains(name[doses[i-1].end:d.start], "/")
		}
		doses = append(doses, d)
	}
	if last := len(doses) - 1; lastUnit >= 0 && lastUnit < last {
		next, _ := utf8.DecodeRuneInString(name[end:])
		if countWord.MatchString(name[end:]) {
			doses[last].maybeCount = true
		} else if unicode.IsLetter(next) && !hours.MatchString(name[end:]) {
			doses = doses[:last] // the 2 in "25mg/2x daily"
		}
	}
	for i := range doses {
		d := &doses[i]
		d.text = name[d.start:d.end]
		d.canonical = canonicalDose(d.number, d.unit)
		d.number = canonicalDose(d.number, "")
		if m := perMl.FindString(name[d.end:]); m != "" && doseUnits[d.unit].canonical == "mg" {
			d.perMlEnd = d.end + len(m)
		}
	}
	return doses
}

// canonicalDose writes an amount in the unit used for its quantity, mass in mg
// and volume in ml, so that equal amounts always give the same text. A number
// that is not clear stays as written, so it only equals the same text.
func canonicalDose(number, unit string) string {
	if !plainNumber.MatchString(number) {
		return number + unit
	}
	return movePoint(number, doseUnits[unit].shift) + doseUnits[unit].canonical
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

// rewriteDoses replaces each of the doses in name by the spelling of the same one
// in spelling, and joins neighbours with a hyphen.
func rewriteDoses(name string, doses, spelling []dose) string {
	if len(doses) == 0 {
		return name
	}
	var b strings.Builder
	last := 0
	for i, d := range doses {
		if between := name[last:d.start]; i > 0 && onlySeparator.MatchString(between) {
			b.WriteByte('-')
		} else {
			b.WriteString(between)
		}
		b.WriteString(spelling[i].canonical)
		last = d.end
	}
	b.WriteString(name[last:])
	return b.String()
}
