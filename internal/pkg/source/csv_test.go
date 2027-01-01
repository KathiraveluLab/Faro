package source

import (
	"bytes"
	"encoding/csv"
	"faro/internal/pkg/detect"
	"faro/internal/pkg/types"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// writeFile creates a file below dir and returns its path.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func record(id, source, patient, text string) types.Record {
	return types.Record{ID: id, Source: source, Attributes: map[string]string{"name": text, "patient": patient}}
}

func TestCsvSourceFetchRecords(t *testing.T) {
	aspirin := record("clinic/1", "clinic", "John Doe", "Aspirin 81 mg")
	tests := []struct {
		name    string
		content string
		want    []types.Record
	}{
		{"plain", "id,patient_name,record_text\n1,John Doe,Aspirin 81 mg\n", []types.Record{aspirin}},
		{"no newline at the end", "id,patient_name,record_text\n1,John Doe,Aspirin 81 mg", []types.Record{aspirin}},
		{"windows line endings", "id,patient_name,record_text\r\n1,John Doe,Aspirin 81 mg\r\n", []types.Record{aspirin}},
		{"byte order mark", "\xef\xbb\xbfid,patient_name,record_text\n1,John Doe,Aspirin 81 mg\n", []types.Record{aspirin}},
		{"byte order mark and quotes", "\xef\xbb\xbf\"id\",\"patient_name\",\"record_text\"\n1,John Doe,Aspirin 81 mg\n", []types.Record{aspirin}},
		{"semicolons", "id;patient_name;record_text\n1;John Doe;Aspirin 81 mg\n", []types.Record{aspirin}},
		{"tabs", "id\tpatient_name\trecord_text\n1\tJohn Doe\tAspirin 81 mg\n", []types.Record{aspirin}},
		{"quoted commas", "id;patient_name;record_text;\"notes,a,b,c,d\"\n1;John Doe;Aspirin 81 mg;example\n", []types.Record{aspirin}},
		{
			"quoted semicolon and unquoted commas",
			"id;patient_name;record_text;\"note;unit\";street,city,state,zip,country\n1;Example;Sample;note;address\n",
			[]types.Record{record("clinic/1", "clinic", "Example", "Sample")},
		},
		{"quoted semicolons", "id,patient_name,record_text,\"notes;a;b;c;d\"\n1,John Doe,Aspirin 81 mg,example\n", []types.Record{aspirin}},
		{"tabs with quoted commas", "id\tpatient_name\trecord_text\t\"notes,a,b,c,d\"\n1\tJohn Doe\tAspirin 81 mg\texample\n", []types.Record{aspirin}},
		{"escaped header quotes", "id;\"notes \"\"a,b,c,d,e\"\"\";patient_name;record_text\n1;example;John Doe;Aspirin 81 mg\n", []types.Record{aspirin}},
		{"multiline header", "\"notes\nmore\";id;patient_name;record_text\nexample;1;John Doe;Aspirin 81 mg\n", []types.Record{aspirin}},
		{
			"unquoted competing tabs",
			"id,patient_name,record_text,a\tb\tc\td\te\n1,John Doe,Aspirin 81 mg,extra\n",
			[]types.Record{aspirin},
		},
		{
			"tab header with extra semicolons",
			"id\tpatient_name\trecord_text\ta;b;c;d;e\n1\tJohn Doe\tAspirin 81 mg\textra\n",
			[]types.Record{aspirin},
		},
		{
			"ambiguous header prefers comma on tie",
			"id,patient_name,record_text,x;id;patient_name;record_text\n1,John Doe,Aspirin 81 mg,x;2;Jane;Zinc\n",
			[]types.Record{aspirin},
		},
		{
			"ambiguous header retains semicolon majority",
			"id,patient_name,record_text,x;id;patient_name;record_text;y\n1,John Doe,Aspirin 81 mg,x;2;Jane;Zinc;y\n",
			[]types.Record{record("clinic/2", "clinic", "Jane", "Zinc")},
		},
		{
			"multiline fallback preserves source and rows",
			"\ufeff\"a,b,c,d,e,f\r\nunit\"; SOURCE ;Record_Text;ID;Patient_Name;\"\"\r\nx;Lab;\"a\r\nb\";1;José;\r\ny;;Zinc;2;李;\r\n",
			[]types.Record{record("clinic/1", "Lab", "José", "a\nb"), record("clinic/2", "clinic", "李", "Zinc")},
		},
		{"other order, case and columns", "Record_Text,ward,ID,Patient_Name\nAspirin 81 mg,3B,1,John Doe\n", []types.Record{aspirin}},
		{"spaces around fields", " id , patient_name , record_text \n 1 , John Doe , Aspirin 81 mg \n", []types.Record{aspirin}},
		{"cleared rows", "id,patient_name,record_text\n,,\n\n1,John Doe,Aspirin 81 mg\n , ,\n", []types.Record{aspirin}},
		{"header only", "id,patient_name,record_text\n", nil},
		{
			"comma as the decimal separator", "id;patient_name;record_text\n1;Doe, John;Warfarin 2,5 mg\n",
			[]types.Record{record("clinic/1", "clinic", "Doe, John", "Warfarin 2,5 mg")},
		},
		{
			"quoted fields", "id,patient_name,record_text\n1,\"Doe, John\",\"Take \"\"one\"\"\nat night\"\n",
			[]types.Record{record("clinic/1", "clinic", "Doe, John", "Take \"one\"\nat night")},
		},
		{
			"source column", "id,source,patient_name,record_text\n1,Pharmacy,John Doe,Aspirin 81 mg\n2,,John Doe,ASA 81mg\n",
			[]types.Record{
				record("clinic/1", "Pharmacy", "John Doe", "Aspirin 81 mg"),
				record("clinic/2", "clinic", "John Doe", "ASA 81mg"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "clinic.csv", tt.content)
			got, err := NewCsvSource(path, "clinic").FetchRecords()
			if err != nil {
				t.Fatalf("FetchRecords: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCsvSourceRejectsUnusableFiles(t *testing.T) {
	const header = "id,patient_name,record_text\n"
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"empty file", "", "the file is empty"},
		{"missing column", "id,record_text\n1,Aspirin\n", "no patient_name column"},
		{"missing columns", "mrn,drug\n1,Aspirin\n", "no id or patient_name or record_text column, found mrn, drug"},
		{"repeated column", "id,ID,patient_name,record_text\n", "two id columns"},
		{"row without an id", header + "1,John Doe,Aspirin\n,Jane Smith,Warfarin\n", "line 3: the id is empty"},
		// The quoted field spans two lines, so the row is not the line.
		{"repeated id", header + "7,John Doe,\"Aspirin\ndaily\"\n8,Al,Zinc\n7,Jane Smith,Warfarin\n", "line 5: id \"7\" is already used on line 2"},
		{"too few fields", header + "1,John Doe\n", "line 2"},
		{"too many fields", header + "1,Doe, John,Aspirin\n", "line 2"},
		{"unterminated header quote", "id;patient_name;record_text;\"notes\n", "extraneous or missing \""},
		{"bare header quote", "id;patient_name;record_text;no\"tes\n", "bare \" in non-quoted-field"},
		{"duplicate source", "id;patient_name;record_text;source; SOURCE \n", "two source columns"},
		{"missing text with tabs", "id\tpatient_name\n", "no record_text column"},
		{"short row after multiline header", "\"a,b,c,d\nmore\";id;patient_name;record_text\nx;1;John\n", "line 3: wrong number of fields"},
		{"bad quote after fallback", "id;patient_name;record_text;a,b,c,d,e\n1;John;Aspirin;x\n2;Jane;bad\"quote;y\n", "line 3"},
		// Both headers are valid. A malformed comma row must not switch the schema.
		{"ambiguous header with short row", "id,patient_name,record_text,x;id;patient_name;record_text\nx;2;Jane;Zinc\n", "line 2: wrong number of fields"},
		{"open quote", header + "1,John Doe,\"Aspirin\n", "line"},
		{"latin-1", header + "1,Jos\xe9,Aspirin\n", "not UTF-8"},
		{"utf-16", "\xff\xfei\x00d\x00,\x00", "not UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "clinic.csv", tt.content)
			records, err := NewCsvSource(path, "clinic").FetchRecords()
			if err == nil {
				t.Fatalf("got %d records, want an error", len(records))
			}
			if records != nil {
				t.Errorf("got %d records along with the error", len(records))
			}
			if !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), path) {
				t.Errorf("error %q does not name the file and %q", err, tt.want)
			}
		})
	}

	if _, err := NewCsvSource(filepath.Join(t.TempDir(), "none.csv"), "none").FetchRecords(); !os.IsNotExist(err) {
		t.Errorf("missing file: got %v", err)
	}
}

func TestNewCsvSourcesNamesFiles(t *testing.T) {
	dir := t.TempDir()
	const content = "id,patient_name,record_text\n1,John Doe,Aspirin 81 mg\n"
	north := writeFile(t, dir, "north/export.csv", content)
	south := writeFile(t, dir, "south/export.csv", content)
	lab := writeFile(t, dir, "lab.2026.csv", content)

	sources, err := NewCsvSources([]string{north, south, lab})
	if err != nil {
		t.Fatalf("NewCsvSources: %v", err)
	}
	var ids []string
	for _, s := range sources {
		records, err := s.FetchRecords()
		if err != nil {
			t.Fatalf("FetchRecords: %v", err)
		}
		ids = append(ids, records[0].ID)
	}
	want := []string{filepath.ToSlash(north) + "/1", filepath.ToSlash(south) + "/1", "lab.2026/1"}
	if !slices.Equal(ids, want) {
		t.Errorf("got IDs %q, want %q", ids, want)
	}
}

func TestNewCsvSourcesRejectsRepeatedAndMissingFiles(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "clinic.csv", "id,patient_name,record_text\n")
	link := filepath.Join(dir, "copy.csv")
	if err := os.Link(path, link); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	for _, again := range []string{path, filepath.Join(dir, ".", "clinic.csv"), link} {
		if _, err := NewCsvSources([]string{path, again}); err == nil || !strings.Contains(err.Error(), "same file") {
			t.Errorf("%s twice: got %v", again, err)
		}
	}
	if _, err := NewCsvSources([]string{path, filepath.Join(dir, "none.csv")}); !os.IsNotExist(err) {
		t.Errorf("missing file: got %v", err)
	}
}

// Two hospitals number their records from 1, and share one patient and drug.
func TestCsvFilesAreComparedWithEachOther(t *testing.T) {
	dir := t.TempDir()
	paths := []string{
		writeFile(t, dir, "north.csv", "id,patient_name,record_text\n1,John Doe,ASA 81mg\n2,Jane Smith,Warfarin 5mg\n"),
		writeFile(t, dir, "south.csv", "id;patient_name;record_text\n1;Bob Wilson;Metformin 500mg\n2;John Doe;Aspirin 81 mg\n"),
	}
	sources, err := NewCsvSources(paths)
	if err != nil {
		t.Fatal(err)
	}
	var records []types.Record
	for _, s := range sources {
		fetched, err := s.FetchRecords()
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, fetched...)
	}

	results := detect.NewOrchestrator(detect.Levenshtein{}, detect.NewClinicalNormalizer(), 2).Run(records)
	if len(results) != 1 || results[0].RecordA != "north/1" || results[0].RecordB != "south/2" {
		t.Errorf("got %+v, want only north/1 and south/2", results)
	}
}

func TestNewCsvSourcesRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewCsvSources([]string{dir}); err == nil {
		t.Fatalf("expected error when passing directory %q to NewCsvSources", dir)
	}
}

func TestCsvSourceNilAndEmptyPath(t *testing.T) {
	var nilSrc *CsvSource
	if _, err := nilSrc.FetchRecords(); err == nil {
		t.Fatal("expected error from nil CsvSource.FetchRecords, got nil")
	}
	if _, err := NewCsvSource("", "empty").FetchRecords(); err == nil {
		t.Fatal("expected error from empty path CsvSource.FetchRecords, got nil")
	}
}

// A quoted column containing a literal quote makes the separator unambiguous.
// Vary the other extra column without changing the records we expect to read.
func FuzzCSVHeader(f *testing.F) {
	for _, extra := range []string{"a,b,c,d,e,f", "a;b;c;d;e;f", "a\tb\tc\td\te\tf", "one\n\"two\"", "λ"} {
		f.Add(extra)
	}
	f.Fuzz(func(t *testing.T, extra string) {
		if !utf8.ValidString(extra) {
			t.Skip()
		}
		for _, sep := range []rune{',', ';', '\t'} {
			var buf bytes.Buffer
			w := csv.NewWriter(&buf)
			w.Comma = sep
			if err := w.WriteAll([][]string{
				{"id", "patient_name", "record_text", `note"unit`, "extra:" + extra},
				{"1", "Example", "Sample", "note", "address"},
			}); err != nil {
				t.Fatal(err)
			}
			got, err := (&CsvSource{name: "clinic"}).parse(buf.Bytes())
			want := []types.Record{record("clinic/1", "clinic", "Example", "Sample")}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("separator %q: got %+v, %v; want %+v", sep, got, err, want)
			}
		}
	})
}
