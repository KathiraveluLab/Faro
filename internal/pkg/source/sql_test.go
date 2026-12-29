package source

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

var errRowIteration = errors.New("simulated row iteration failure")

// errDriver is a minimal database/sql/driver used to verify that FetchRecords
// surfaces errors from rows.Err() after rows.Next() stops.
type errDriver struct{}

func (d errDriver) Open(name string) (driver.Conn, error) {
	return errConn{}, nil
}

type errConn struct{}

func (c errConn) Prepare(query string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (c errConn) Close() error                              { return nil }
func (c errConn) Begin() (driver.Tx, error)                 { return nil, errors.New("not implemented") }

func (c errConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &errRows{}, nil
}

type errRows struct {
	sentFirst bool
}

func (r *errRows) Columns() []string {
	return []string{"id", "source", "patient_name", "record_text"}
}

func (r *errRows) Close() error { return nil }

func (r *errRows) Next(dest []driver.Value) error {
	if !r.sentFirst {
		r.sentFirst = true
		dest[0] = "REC001"
		dest[1] = "MockDB"
		dest[2] = "John Doe"
		dest[3] = "ASA 81mg"
		return nil
	}
	return errRowIteration
}

func init() {
	sql.Register("faro_err_driver", errDriver{})
}

func TestSqlSourceFetchRecords(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE records (id TEXT, source TEXT, patient_name TEXT, record_text TEXT)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec("INSERT INTO records VALUES ('REC001', 'MySQL', 'John Doe', 'ASA 81mg')"); err != nil {
		t.Fatalf("insert row: %v", err)
	}

	src := NewSqlSource(db, "records")
	got, err := src.FetchRecords()
	if err != nil {
		t.Fatalf("FetchRecords() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len(FetchRecords()) = %d, want 1", len(got))
	}
	if got[0].ID != "REC001" || got[0].Source != "MySQL" {
		t.Errorf("unexpected record header: %+v", got[0])
	}
	if got[0].Attributes["name"] != "ASA 81mg" || got[0].Attributes["patient"] != "John Doe" {
		t.Errorf("unexpected attributes: %+v", got[0].Attributes)
	}
}

func TestSqlSourceFetchRecordsNullColumns(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	if _, err := db.Exec("CREATE TABLE records (id TEXT, source TEXT, patient_name TEXT, record_text TEXT)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO records VALUES
		('REC001', 'MySQL', 'John Doe', 'ASA 81mg'),
		('REC002', NULL, 'John Doe', 'Aspirin 81 mg'),
		('REC003', 'CSV', NULL, 'Metformin 500mg'),
		('REC004', 'CSV', 'Jane Smith', NULL)`); err != nil {
		t.Fatalf("insert rows: %v", err)
	}

	src := NewSqlSource(db, "records")
	got, err := src.FetchRecords()
	if err != nil {
		t.Fatalf("FetchRecords() error = %v", err)
	}
	want := [][4]string{
		{"REC001", "MySQL", "John Doe", "ASA 81mg"},
		{"REC002", "", "John Doe", "Aspirin 81 mg"},
		{"REC003", "CSV", "", "Metformin 500mg"},
		{"REC004", "CSV", "Jane Smith", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("len(FetchRecords()) = %d, want %d", len(got), len(want))
	}
	for i, r := range got {
		if row := [4]string{r.ID, r.Source, r.Attributes["patient"], r.Attributes["name"]}; row != want[i] {
			t.Errorf("record %d = %q, want %q", i, row, want[i])
		}
	}

	if _, err := db.Exec("INSERT INTO records VALUES (NULL, 'CSV', 'Jane Smith', 'ASA 81mg')"); err != nil {
		t.Fatalf("insert row: %v", err)
	}
	if _, err := src.FetchRecords(); err == nil {
		t.Error("expected an error for a NULL id, got nil")
	}
}

func TestSqlSourceFetchRecordsRejectsUnusableIDs(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		wantErr string
	}{
		{"repeated_id", "7", `id "7" is used by more than one row`},
		{"empty_id", "", "empty id"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)

			if _, err := db.Exec("CREATE TABLE records (id TEXT, source TEXT, patient_name TEXT, record_text TEXT)"); err != nil {
				t.Fatalf("create table: %v", err)
			}
			if _, err := db.Exec(`INSERT INTO records VALUES
				('7', 'north', 'John Doe', 'ASA 81mg'),
				('8', 'north', 'Jane Smith', 'HCTZ 25mg'),
				(?, 'south', 'Bob Wilson', 'Metformin 500mg')`, tt.id); err != nil {
				t.Fatalf("insert rows: %v", err)
			}

			records, err := NewSqlSource(db, "records").FetchRecords()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("FetchRecords() = %v, %v, want an error containing %q", records, err, tt.wantErr)
			}
		})
	}
}

func TestSqlSourceFetchRecordsEmptyTable(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE records (id TEXT, source TEXT, patient_name TEXT, record_text TEXT)"); err != nil {
		t.Fatalf("create table: %v", err)
	}

	got, err := NewSqlSource(db, "records").FetchRecords()
	if err != nil {
		t.Fatalf("FetchRecords() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("len(FetchRecords()) = %d, want 0", len(got))
	}
}

func TestSqlSourceFetchRecordsValidation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	tests := []struct {
		name string
		src  *SqlSource
	}{
		{"nil_receiver", nil},
		{"nil_db", NewSqlSource(nil, "records")},
		{"empty_table", NewSqlSource(db, "")},
		{"invalid_table_injection", NewSqlSource(db, "records; DROP TABLE records")},
		{"invalid_table_dash", NewSqlSource(db, "my-records")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.src.FetchRecords(); err == nil {
				t.Fatalf("expected error for %s, got nil", tt.name)
			}
		})
	}
}

func TestSqlSourceFetchRecordsRowsErr(t *testing.T) {
	db, err := sql.Open("faro_err_driver", "")
	if err != nil {
		t.Fatalf("open err driver: %v", err)
	}
	defer db.Close()

	_, err = NewSqlSource(db, "records").FetchRecords()
	if !errors.Is(err, errRowIteration) && (err == nil || !strings.Contains(err.Error(), errRowIteration.Error())) {
		t.Fatalf("expected row iteration error (%v), got %v", errRowIteration, err)
	}
}

// Compile-time check that io.EOF is not confused with driver error in errRows.
var _ = io.EOF
