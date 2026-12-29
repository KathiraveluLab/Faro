package source

import (
	"errors"
	"faro/internal/pkg/detect"
	"faro/internal/pkg/types"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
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

func TestTciaSourceSeriesRequest(t *testing.T) {
	const studyUID = "1.2.3&Collection=OTHER#+%20"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/getPatientStudy":
			w.Write([]byte(`[{"StudyInstanceUID":"` + studyUID + `"}]`))
		case "/v1/getSeries":
			q := r.URL.Query()
			if got := q.Get("StudyInstanceUID"); got != studyUID {
				t.Errorf("StudyInstanceUID = %q, want %q", got, studyUID)
			}
			if q.Has("Collection") {
				t.Errorf("unexpected injected Collection param = %q", q.Get("Collection"))
			}
			if got := q.Get("format"); got != "json" {
				t.Errorf("format = %q, want json", got)
			}
			if got := r.Header.Get("api-key"); got != "secret-key" {
				t.Errorf("api-key = %q, want secret-key", got)
			}
			w.Write([]byte(`[{"SeriesInstanceUID":"1.2.3.1","SeriesDescription":"Axial","Modality":"CT"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	meta, err := NewTciaSource(ts.URL+"/v1", "secret-key").FetchMetadata("PAT001")
	if err != nil {
		t.Fatalf("FetchMetadata failed: %v", err)
	}
	want := []types.SeriesLevel{{SeriesInstanceUID: "1.2.3.1", SeriesDescription: "Axial", Modality: "CT"}}
	if len(meta.Studies) != 1 || !reflect.DeepEqual(meta.Studies[0].Series, want) {
		t.Errorf("studies = %+v, want one study with series %+v", meta.Studies, want)
	}
}

func TestTciaSourceSeriesResponses(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{name: "non_200", status: http.StatusBadGateway, body: `[]`, wantErr: true},
		{name: "truncated_json", status: http.StatusOK, body: `[{"SeriesInstanceUID":`, wantErr: true},
		{name: "empty_list", status: http.StatusOK, body: `[]`},
		{name: "empty_body", status: http.StatusOK, body: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/getPatientStudy" {
					w.Write([]byte(`[{"StudyInstanceUID":"1.2.3"}]`))
					return
				}
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer ts.Close()

			meta, err := NewTciaSource(ts.URL, "").FetchMetadata("PAT001")
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("FetchMetadata failed: %v", err)
			}
			if len(meta.Studies) != 1 || len(meta.Studies[0].Series) != 0 {
				t.Errorf("studies = %+v, want one study with no series", meta.Studies)
			}
		})
	}
}

func TestTciaSourceNoStudies(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/getPatientStudy" {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	defer ts.Close()

	meta, err := NewTciaSource(ts.URL, "").FetchMetadata("PAT001")
	if err != nil {
		t.Fatalf("FetchMetadata failed: %v", err)
	}
	if len(meta.Studies) != 0 {
		t.Errorf("studies = %+v, want none", meta.Studies)
	}
}

func TestTciaSourceSeriesConnectionDropped(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/getPatientStudy" {
			w.Write([]byte(`[{"StudyInstanceUID":"1.2.3"}]`))
			return
		}
		panic(http.ErrAbortHandler)
	}))
	defer ts.Close()

	if _, err := NewTciaSource(ts.URL, "").FetchMetadata("PAT001"); err == nil {
		t.Fatal("expected error for dropped connection, got nil")
	}
}

func TestTciaSourceValidation(t *testing.T) {
	var nilSrc *TciaSource
	if _, err := nilSrc.FetchMetadata("PAT001"); err == nil {
		t.Fatal("expected error from nil TciaSource, got nil")
	}

	if _, err := NewTciaSource("", "").FetchMetadata("PAT001"); err == nil {
		t.Fatal("expected error for empty BaseURL, got nil")
	}
	if _, err := NewTciaSource("/relative/path", "").FetchMetadata("PAT001"); err == nil {
		t.Fatal("expected error for relative BaseURL, got nil")
	}

	seriesCalled := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/getPatientStudy":
			w.Write([]byte(`[{"StudyInstanceUID":""}]`))
		case "/getSeries":
			seriesCalled = true
			w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	src := NewTciaSource(ts.URL, "")
	if _, err := src.FetchMetadata(""); err == nil {
		t.Fatal("expected error for empty patientID, got nil")
	}

	meta, err := src.FetchMetadata("PAT001")
	if err != nil {
		t.Fatalf("FetchMetadata failed: %v", err)
	}
	if seriesCalled {
		t.Fatal("expected getSeries not to be called for empty StudyInstanceUID")
	}
	if len(meta.Studies) != 1 || len(meta.Studies[0].Series) != 0 {
		t.Errorf("unexpected studies: %+v", meta.Studies)
	}
}
