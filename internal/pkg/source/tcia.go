package source

import (
	"encoding/json"
	"faro/internal/pkg/types"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const defaultTciaTimeout = 30 * time.Second

// TciaSource implements the Source interface for The Cancer Imaging Archive REST API.
type TciaSource struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

func NewTciaSource(baseURL, apiKey string) *TciaSource {
	return &TciaSource{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Client:  &http.Client{Timeout: defaultTciaTimeout},
	}
}

func (s *TciaSource) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: defaultTciaTimeout}
}

func (s *TciaSource) FetchRecords() ([]types.Record, error) {
	// TCIA is primarily for image metadata, but we can fetch patient collections
	// as textual records for discovery purposes.
	return nil, fmt.Errorf("textual record fetching not implemented for TCIA source")
}

func (s *TciaSource) FetchMetadata(patientID string) (types.MedicalImageMetadata, error) {
	if s == nil {
		return types.MedicalImageMetadata{}, fmt.Errorf("tcia source is nil")
	}
	if patientID == "" {
		return types.MedicalImageMetadata{}, fmt.Errorf("patient ID must not be empty")
	}

	// 1. Fetch Studies for the Patient
	studies, err := s.getStudies(patientID)
	if err != nil {
		return types.MedicalImageMetadata{}, err
	}

	// 2. Wrap in the hierarchical model
	result := types.MedicalImageMetadata{
		PatientID: patientID,
		Studies:   studies,
	}

	return result, nil
}

func (s *TciaSource) get(name, key, value string, out any) error {
	if s == nil {
		return fmt.Errorf("tcia source is nil")
	}
	base, err := url.Parse(s.BaseURL)
	if err != nil {
		return err
	}
	if base.Scheme == "" || base.Host == "" {
		return fmt.Errorf("invalid TCIA base URL %q", s.BaseURL)
	}
	endpoint := base.JoinPath(name)
	q := endpoint.Query()
	q.Set(key, value)
	q.Set("format", "json")
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequest(http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}

	if s.APIKey != "" {
		req.Header.Add("api-key", s.APIKey)
	}

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TCIA API returned status %d", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil && err != io.EOF {
		return err
	}
	return nil
}

func (s *TciaSource) getStudies(patientID string) ([]types.StudyLevel, error) {
	var tciaStudies []struct {
		StudyInstanceUID string `json:"StudyInstanceUID"`
		StudyDate        string `json:"StudyDate"`
		StudyDescription string `json:"StudyDescription"`
	}

	if err := s.get("getPatientStudy", "PatientID", patientID, &tciaStudies); err != nil {
		return nil, err
	}

	var studies []types.StudyLevel
	for _, ts := range tciaStudies {
		var series []types.SeriesLevel
		if ts.StudyInstanceUID != "" {
			var err error
			series, err = s.getSeries(ts.StudyInstanceUID)
			if err != nil {
				return nil, err
			}
		}
		studies = append(studies, types.StudyLevel{
			StudyInstanceUID: ts.StudyInstanceUID,
			StudyDate:        ts.StudyDate,
			StudyDescription: ts.StudyDescription,
			Series:           series,
		})
	}

	return studies, nil
}

func (s *TciaSource) getSeries(studyUID string) ([]types.SeriesLevel, error) {
	var tciaSeries []struct {
		SeriesInstanceUID string `json:"SeriesInstanceUID"`
		SeriesDescription string `json:"SeriesDescription"`
		Modality          string `json:"Modality"`
	}

	if err := s.get("getSeries", "StudyInstanceUID", studyUID, &tciaSeries); err != nil {
		return nil, err
	}

	var series []types.SeriesLevel
	for _, ts := range tciaSeries {
		series = append(series, types.SeriesLevel{
			SeriesInstanceUID: ts.SeriesInstanceUID,
			SeriesDescription: ts.SeriesDescription,
			Modality:          ts.Modality,
		})
	}

	return series, nil
}
