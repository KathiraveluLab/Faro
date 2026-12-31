package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDemo(t *testing.T) {
	records, err := loadDemo()
	if err != nil {
		t.Fatalf("loadDemo() error = %v", err)
	}
	if len(records) != 20 {
		t.Fatalf("len(loadDemo()) = %d, want 20", len(records))
	}
	for i, r := range records {
		if r.ID == "" || r.Source == "" {
			t.Errorf("record %d missing ID or Source: %+v", i, r)
		}
		if r.Attributes["name"] == "" || r.Attributes["patient"] == "" {
			t.Errorf("record %d missing name or patient: %+v", i, r)
		}
	}
}

func TestLoadFiles(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.csv")
	f2 := filepath.Join(dir, "b.csv")

	if err := os.WriteFile(f1, []byte("id,patient_name,record_text\n1,John Doe,ASA 81mg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("id;patient_name;record_text\n2;Jane Smith;HCTZ 25mg\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	records, err := loadFiles([]string{f1, f2})
	if err != nil {
		t.Fatalf("loadFiles() error = %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("len(loadFiles()) = %d, want 2", len(records))
	}
	if records[0].ID != "a/1" || records[1].ID != "b/2" {
		t.Errorf("unexpected record IDs: %q, %q", records[0].ID, records[1].ID)
	}

	if _, err := loadFiles([]string{filepath.Join(dir, "missing.csv")}); err == nil {
		t.Fatal("expected error for missing CSV file, got nil")
	}
	if _, err := loadFiles([]string{f1, f1}); err == nil {
		t.Fatal("expected error for repeated CSV file, got nil")
	}
}
