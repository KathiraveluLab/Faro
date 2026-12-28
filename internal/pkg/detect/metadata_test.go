package detect

import (
	"faro/internal/pkg/types"
	"math"
	"testing"
)

func makeStudyMetadata(patientID, studyUID string, seriesUIDs ...string) types.MedicalImageMetadata {
	series := make([]types.SeriesLevel, len(seriesUIDs))
	for i, uid := range seriesUIDs {
		series[i] = types.SeriesLevel{SeriesInstanceUID: uid, Modality: "CT"}
	}
	return types.MedicalImageMetadata{
		PatientID: patientID,
		Studies: []types.StudyLevel{{
			StudyInstanceUID: studyUID,
			Series:           series,
		}},
	}
}

func TestCompareStudiesSeriesOverlap(t *testing.T) {
	tests := []struct {
		name      string
		seriesA   []string
		seriesB   []string
		wantScore float64
		wantDup   bool
	}{
		{
			name:      "repeated_uid_in_one_study",
			seriesA:   []string{"1.2.3.1", "1.2.3.1"},
			seriesB:   []string{"1.2.3.1"},
			wantScore: 1.0,
			wantDup:   true,
		},
		{
			name:      "repeated_uids_in_both_studies",
			seriesA:   []string{"1.2.3.1", "1.2.3.1", "1.2.3.2"},
			seriesB:   []string{"1.2.3.1", "1.2.3.3", "1.2.3.3"},
			wantScore: 1.0 / 3.0,
			wantDup:   false,
		},
		{
			name:      "partial_overlap_above_threshold",
			seriesA:   []string{"1.2.3.1", "1.2.3.2", "1.2.3.3"},
			seriesB:   []string{"1.2.3.1", "1.2.3.2"},
			wantScore: 2.0 / 3.0,
			wantDup:   true,
		},
		{
			name:      "disjoint_series",
			seriesA:   []string{"1.2.3.1"},
			seriesB:   []string{"1.2.3.2"},
			wantScore: 0.0,
			wantDup:   false,
		},
		{
			name:      "empty_series",
			seriesA:   nil,
			seriesB:   []string{"1.2.3.1"},
			wantScore: 0.0,
			wantDup:   false,
		},
		{
			name:      "blank_uids_only",
			seriesA:   []string{""},
			seriesB:   []string{""},
			wantScore: 0.0,
			wantDup:   false,
		},
		{
			name:      "blank_and_disjoint_uids",
			seriesA:   []string{"", "1.2.3.1"},
			seriesB:   []string{"", "1.2.3.2"},
			wantScore: 0.0,
			wantDup:   false,
		},
		{
			name:      "blank_and_shared_uid",
			seriesA:   []string{"", "1.2.3.1"},
			seriesB:   []string{"1.2.3.1"},
			wantScore: 1.0,
			wantDup:   true,
		},
	}

	d := MetadataDetector{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := makeStudyMetadata("PAT001", "1.2.3", tc.seriesA...)
			b := makeStudyMetadata("PAT002", "1.2.3", tc.seriesB...)

			ab := d.CompareStudies(a, b)
			ba := d.CompareStudies(b, a)

			if len(ab) != 1 || len(ba) != 1 {
				t.Fatalf("expected 1 result each, got len(ab)=%d len(ba)=%d", len(ab), len(ba))
			}
			for _, res := range []types.SimilarityResult{ab[0], ba[0]} {
				if res.Score < 0.0 || res.Score > 1.0 {
					t.Fatalf("score out of [0, 1] bounds: %v", res.Score)
				}
				if math.Abs(res.Score-tc.wantScore) > 1e-9 {
					t.Fatalf("got score %v, want %v", res.Score, tc.wantScore)
				}
				if res.IsDuplicate != tc.wantDup {
					t.Fatalf("got IsDuplicate=%v, want %v", res.IsDuplicate, tc.wantDup)
				}
			}
			if ab[0].Score != ba[0].Score || ab[0].IsDuplicate != ba[0].IsDuplicate {
				t.Fatalf("asymmetric results: ab=%+v ba=%+v", ab[0], ba[0])
			}
		})
	}
}

func TestCompareStudiesSkipsBlankStudyUIDs(t *testing.T) {
	a := makeStudyMetadata("PAT001", "", "1.2.3.1")
	b := makeStudyMetadata("PAT002", "", "1.2.3.1")

	if results := (MetadataDetector{}).CompareStudies(a, b); len(results) != 0 {
		t.Fatalf("got %+v, want no results for blank study UIDs", results)
	}
}
