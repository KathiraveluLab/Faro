package source

import (
	"bytes"
	"encoding/csv"
	"errors"
	"faro/internal/pkg/types"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// The columns a CSV file needs, named as in the table SqlSource reads. The
// source column is optional.
const (
	csvID      = "id"
	csvPatient = "patient_name"
	csvText    = "record_text"
	csvSource  = "source"
)

// CsvSource implements the Source interface for a CSV file with a header row.
type CsvSource struct {
	path string
	name string
}

// NewCsvSource reads records from the file at path. name stands for the file
// in the results: it prefixes every record ID, because two exports can use the
// same IDs for different records, and it is the Source of records that do not
// name their own.
func NewCsvSource(path, name string) *CsvSource {
	return &CsvSource{path: path, name: name}
}

// NewCsvSources returns a source for each file, named after the file without
// its extension. Files that would share a name are named by their path.
func NewCsvSources(paths []string) ([]*CsvSource, error) {
	base := func(path string) string {
		file := filepath.Base(path)
		return strings.TrimSuffix(file, filepath.Ext(file))
	}

	files := make([]os.FileInfo, 0, len(paths))
	count := make(map[string]int)
	for i, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a directory", path)
		}
		// Scanning a file against itself would report every record in it.
		for j, other := range files {
			if os.SameFile(info, other) {
				return nil, fmt.Errorf("%s and %s are the same file", paths[j], path)
			}
		}
		files = append(files, info)
		count[base(paths[i])]++
	}

	sources := make([]*CsvSource, 0, len(paths))
	for _, path := range paths {
		name := base(path)
		if count[name] > 1 {
			name = filepath.ToSlash(filepath.Clean(path))
		}
		sources = append(sources, NewCsvSource(path, name))
	}
	return sources, nil
}

// FetchRecords reads the whole file. It returns an error naming the line for a
// row it cannot use, rather than scanning a part of the file.
func (s *CsvSource) FetchRecords() ([]types.Record, error) {
	if s == nil {
		return nil, errors.New("csv source is nil")
	}
	if strings.TrimSpace(s.path) == "" {
		return nil, errors.New("csv source path is empty")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	records, err := s.parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	return records, nil
}

func (s *CsvSource) parse(data []byte) ([]types.Record, error) {
	// Excel starts its UTF-8 files with a byte order mark.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	// Other encodings would garble names without an error.
	if !utf8.Valid(data) {
		return nil, errors.New("not UTF-8 text, save the file as \"CSV UTF-8\"")
	}

	reader, columns, err := readCSVHeader(data)
	if err != nil {
		return nil, err
	}

	var records []types.Record
	lines := make(map[string]int) // the line of each ID
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return records, nil
		}
		if err != nil {
			return nil, err // names the line itself
		}
		line, _ := reader.FieldPos(0)
		field := func(column string) string {
			if i, ok := columns[column]; ok {
				return strings.TrimSpace(row[i])
			}
			return ""
		}

		// Spreadsheets export rows that were cleared as rows of empty fields.
		if strings.TrimSpace(strings.Join(row, "")) == "" {
			continue
		}
		id := field(csvID)
		if id == "" {
			return nil, fmt.Errorf("line %d: the %s is empty", line, csvID)
		}
		if first, seen := lines[id]; seen {
			return nil, fmt.Errorf("line %d: %s %q is already used on line %d", line, csvID, id, first)
		}
		lines[id] = line

		origin := field(csvSource)
		if origin == "" {
			origin = s.name
		}
		records = append(records, types.Record{
			ID:     s.name + "/" + id,
			Source: origin,
			Attributes: map[string]string{
				"name":    field(csvText),
				"patient": field(csvPatient),
			},
		})
	}
}

// FetchMetadata reports that a CSV file holds no imaging metadata.
func (s *CsvSource) FetchMetadata(patientID string) (types.MedicalImageMetadata, error) {
	return types.MedicalImageMetadata{}, errors.New("metadata fetching not implemented for CSV source")
}

// readCSVHeader returns the reader positioned at the first data row. Try the
// original delimiter first to preserve ambiguous headers and error messages.
// Punctuation in extra columns can outnumber the actual separators.
func readCSVHeader(data []byte) (*csv.Reader, map[string]int, error) {
	preferred := preferredDelimiter(data)
	var firstErr error
	for i, sep := range []rune{preferred, ',', ';', '\t'} {
		if i > 0 && sep == preferred {
			continue
		}
		reader := csv.NewReader(bytes.NewReader(data))
		reader.Comma = sep
		header, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return nil, nil, errors.New("the file is empty")
		}
		var columns map[string]int
		if err == nil {
			columns, err = findColumns(header)
		}
		if err == nil {
			return reader, columns, nil
		}
		if i == 0 {
			firstErr = err
		}
	}
	return nil, nil, firstErr
}

func preferredDelimiter(data []byte) rune {
	header, _, _ := bytes.Cut(data, []byte("\n"))
	best, most := ',', bytes.Count(header, []byte(","))
	for _, candidate := range []rune{';', '\t'} {
		if n := bytes.Count(header, []byte(string(candidate))); n > most {
			best, most = candidate, n
		}
	}
	return best
}

// findColumns returns the position of each known column in the header. Other
// columns are ignored.
func findColumns(header []string) (map[string]int, error) {
	columns := make(map[string]int)
	for i, title := range header {
		name := strings.ToLower(strings.TrimSpace(title))
		switch name {
		case csvID, csvPatient, csvText, csvSource:
			if _, seen := columns[name]; seen {
				return nil, fmt.Errorf("the header has two %s columns", name)
			}
			columns[name] = i
		}
	}
	var missing []string
	for _, name := range []string{csvID, csvPatient, csvText} {
		if _, ok := columns[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the header has no %s column, found %s",
			strings.Join(missing, " or "), strings.Join(header, ", "))
	}
	return columns, nil
}
