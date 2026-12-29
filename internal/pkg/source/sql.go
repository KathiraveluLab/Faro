package source

import (
	"database/sql"
	"faro/internal/pkg/types"
	"fmt"
	"regexp"
)

var validTableName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// SqlSource implements the Source interface for clinical SQL databases.
type SqlSource struct {
	db        *sql.DB
	tableName string
}

func NewSqlSource(db *sql.DB, tableName string) *SqlSource {
	return &SqlSource{
		db:        db,
		tableName: tableName,
	}
}

func (s *SqlSource) FetchRecords() ([]types.Record, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("sql source database is nil")
	}
	if !validTableName.MatchString(s.tableName) {
		return nil, fmt.Errorf("invalid table name %q", s.tableName)
	}

	query := fmt.Sprintf("SELECT id, source, patient_name, record_text FROM %s", s.tableName)
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []types.Record
	seen := make(map[string]bool)
	for rows.Next() {
		var id string
		var src, patient, text sql.NullString
		if err := rows.Scan(&id, &src, &patient, &text); err != nil {
			return nil, err
		}
		if id == "" {
			return nil, fmt.Errorf("a row of table %s has an empty id", s.tableName)
		}
		if seen[id] {
			return nil, fmt.Errorf("id %q is used by more than one row of table %s", id, s.tableName)
		}
		seen[id] = true
		records = append(records, types.Record{
			ID:     id,
			Source: src.String,
			Attributes: map[string]string{
				"name":    text.String,
				"patient": patient.String,
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func (s *SqlSource) FetchMetadata(patientID string) (types.MedicalImageMetadata, error) {
	// In a real application, imaging metadata might also be cached in a sidecar SQL table.
	// For this prototype, we'll return an empty set or a placeholder error.
	return types.MedicalImageMetadata{}, fmt.Errorf("metadata fetching not implemented for SQL source")
}
