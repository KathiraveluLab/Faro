package source

import (
	"encoding/json"
	"faro/internal/pkg/types"
	"fmt"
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

func (s *TciaSource) getStudies(patientID string) ([]types.StudyLevel, error) {
	base, err := url.Parse(s.BaseURL)
	if err != nil {
		return nil, err
	}
	endpoint := base.JoinPath("getPatientStudy")
	q := endpoint.Query()
	q.Set("PatientID", patientID)
	q.Set("format", "json")
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequest(http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}

	if s.APIKey != "" {
		req.Header.Add("api-key", s.APIKey)
	}

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TCIA API returned status %d", resp.StatusCode)
	}

	var tciaStudies []struct {
		StudyInstanceUID string `json:"StudyInstanceUID"`
		StudyDate        string `json:"StudyDate"`
		StudyDescription string `json:"StudyDescription"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&tciaStudies); err != nil {
		return nil, err
	}

	var studies []types.StudyLevel
	for _, ts := range tciaStudies {
		studies = append(studies, types.StudyLevel{
			StudyInstanceUID: ts.StudyInstanceUID,
			StudyDate:        ts.StudyDate,
			StudyDescription: ts.StudyDescription,
		})
	}

	return studies, nil
}
