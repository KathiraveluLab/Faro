package storage

import (
	"faro/internal/pkg/types"
	"testing"
)

func TestMemoryStoreCopiesAttributes(t *testing.T) {
	tests := []struct {
		name string
		edit func(t *testing.T, store *MemoryStore, saved types.Record)
	}{
		{
			name: "record_passed_to_PutRecord",
			edit: func(t *testing.T, store *MemoryStore, saved types.Record) {
				saved.Attributes["patient"] = "changed"
			},
		},
		{
			name: "record_from_GetRecord",
			edit: func(t *testing.T, store *MemoryStore, saved types.Record) {
				got, err := store.GetRecord(saved.ID)
				if err != nil {
					t.Fatalf("GetRecord: %v", err)
				}
				got.Attributes["patient"] = "changed"
			},
		},
		{
			name: "record_from_ListRecords",
			edit: func(t *testing.T, store *MemoryStore, saved types.Record) {
				records, err := store.ListRecords()
				if err != nil || len(records) != 1 {
					t.Fatalf("ListRecords = %v, %v, want one record", records, err)
				}
				records[0].Attributes["patient"] = "changed"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := NewMemoryStore()
			record := types.Record{ID: "REC001", Attributes: map[string]string{"patient": "John Doe"}}
			if err := store.PutRecord(record); err != nil {
				t.Fatalf("PutRecord: %v", err)
			}

			tc.edit(t, store, record)

			got, err := store.GetRecord("REC001")
			if err != nil {
				t.Fatalf("GetRecord: %v", err)
			}
			if got.Attributes["patient"] != "John Doe" {
				t.Errorf("stored patient = %q, want %q", got.Attributes["patient"], "John Doe")
			}
		})
	}
}
