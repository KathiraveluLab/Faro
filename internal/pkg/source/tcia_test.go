package source

import (
	"errors"
	"faro/internal/pkg/detect"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTciaSourceEscapesPatientID(t *testing.T) {
	tests := []struct {
		name      string
		basePath  string
		patientID string
	}{
		{name: "plain_id", basePath: "/v1", patientID: "PAT001"},
		{name: "trailing_slash_base", basePath: "/v1/", patientID: "PAT001"},
		{name: "space_in_id", basePath: "/v1", patientID: "PAT 001"},
		{name: "hash_in_id", basePath: "/v1", patientID: "PAT#001"},
		{name: "ampersand_in_id", basePath: "/v1", patientID: "PAT001&Collection=OTHER"},
		{name: "plus_and_percent", basePath: "/v1", patientID: "PAT+001%20A"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotPatientID, gotFormat, gotCollection, gotAPIKey string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/getSeries" {
					return
				}
				gotPath = r.URL.Path
				q := r.URL.Query()
				gotPatientID = q.Get("PatientID")
				gotFormat = q.Get("format")
				gotCollection = q.Get("Collection")
				gotAPIKey = r.Header.Get("api-key")
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`[{"StudyInstanceUID":"1.2.3","StudyDate":"2026-01-01","StudyDescription":"CT Chest"}]`))
			}))
			defer ts.Close()

			src := NewTciaSource(ts.URL+tc.basePath, "secret-key")
			meta, err := src.FetchMetadata(tc.patientID)
			if err != nil {
				t.Fatalf("FetchMetadata(%q) failed: %v", tc.patientID, err)
			}

			if gotPath != "/v1/getPatientStudy" {
				t.Errorf("path = %q, want /v1/getPatientStudy", gotPath)
			}
			if gotPatientID != tc.patientID {
				t.Errorf("PatientID = %q, want %q", gotPatientID, tc.patientID)
			}
			if gotFormat != "json" {
				t.Errorf("format = %q, want json", gotFormat)
			}
			if gotCollection != "" {
				t.Errorf("unexpected injected Collection param = %q", gotCollection)
			}
			if gotAPIKey != "secret-key" {
				t.Errorf("api-key = %q, want secret-key", gotAPIKey)
			}
			if meta.PatientID != tc.patientID || len(meta.Studies) != 1 || meta.Studies[0].StudyInstanceUID != "1.2.3" {
				t.Errorf("unexpected metadata: %+v", meta)
			}
		})
	}
}

func TestTciaSourceTimeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer ts.Close()

	src := NewTciaSource(ts.URL, "")
	if src.Client == nil || src.Client.Timeout <= 0 {
		t.Fatalf("expected positive default HTTP timeout, got %+v", src.Client)
	}
	if zeroClient := (&TciaSource{BaseURL: ts.URL}).httpClient(); zeroClient.Timeout <= 0 {
		t.Fatalf("expected positive fallback HTTP timeout, got %v", zeroClient.Timeout)
	}

	src.Client = &http.Client{Timeout: 50 * time.Millisecond}
	_, err := src.FetchMetadata("PAT001")
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("expected net.Error timeout, got %v", err)
	}
}

func TestTciaSourceNonOKStatus(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream failure", http.StatusBadGateway)
	}))
	defer ts.Close()

	_, err := NewTciaSource(ts.URL, "").FetchMetadata("PAT001")
	if err == nil {
		t.Fatal("expected error for non-200 response, got nil")
	}
}

func TestTciaSourceStudiesMatchInCompareStudies(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getPatientStudy":
			w.Write([]byte(`[{"StudyInstanceUID":"1.2.3","StudyDate":"2026-01-01","StudyDescription":"CT Chest"}]`))
		case "/getSeries":
			w.Write([]byte(`[{"SeriesInstanceUID":"1.2.3.1","StudyInstanceUID":"1.2.3","Modality":"CT","SeriesDescription":"Axial","ImageCount":120},
				{"SeriesInstanceUID":"1.2.3.2","StudyInstanceUID":"1.2.3","Modality":"SEG","ImageCount":1}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	src := NewTciaSource(ts.URL, "")
	first, err := src.FetchMetadata("PAT001")
	if err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	second, err := src.FetchMetadata("PAT001")
	if err != nil {
		t.Fatalf("second fetch failed: %v", err)
	}

	results := detect.MetadataDetector{}.CompareStudies(first, second)
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if !results[0].IsDuplicate || results[0].Score != 1 {
		t.Errorf("same patient fetched twice: duplicate = %v, score = %v, want true, 1", results[0].IsDuplicate, results[0].Score)
	}
}
