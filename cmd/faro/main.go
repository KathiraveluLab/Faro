package main

import (
	"database/sql"
	"faro/internal/pkg/detect"
	"faro/internal/pkg/server"
	"faro/internal/pkg/source"
	"faro/internal/pkg/storage"
	"faro/internal/pkg/types"
	"flag"
	"fmt"
	"os"

	"github.com/nats-io/nats.go"
	_ "modernc.org/sqlite"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: faro [file.csv ...]\n\nScans the records of the CSV files for duplicates, or built-in demo records if no file is given.")
	}
	flag.Parse()
	files := flag.Args()

	fmt.Println("Faro Near-Duplicate Detection Engine (Prototype)")

	// 1. Initialize storage and components
	store := storage.NewMemoryStore()
	measure := detect.Levenshtein{}
	normalizer := detect.NewClinicalNormalizer()

	// 2. Initialize and start the Resolution Dashboard (Phase 7)
	srv := server.NewServer(store)
	go func() {
		if err := srv.Start(":8089"); err != nil {
			fmt.Printf("Dashboard error: %v\n", err)
		}
	}()

	// 3. Initialize Source Adapters (Phase 5)
	fmt.Println("\nInitializing Source Adapters...")
	var records []types.Record
	var err error
	if len(files) > 0 {
		records, err = loadFiles(files)
	} else {
		records, err = loadDemo()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	for _, r := range records {
		store.PutRecord(r)
	}

	// 4. Distributed Mode (Phase 6)
	natsURL := os.Getenv("NATS_URL")
	if natsURL == "" {
		natsURL = nats.DefaultURL
	}
	distributed := distribute(natsURL, records, handleResults(store, srv))

	// 5. Run Concurrent Discovery (Phase 4) and Broadcast (Phase 7)
	var finalResults []types.SimilarityResult
	if !distributed {
		fmt.Println("\nRunning concurrent discovery...")
		finalResults = detect.NewOrchestrator(measure, normalizer, 4).Run(records)
	}
	unknown := 0
	for _, res := range finalResults {
		// Save to store
		store.PutDuplicate(res)
		if res.PatientUnknown {
			unknown++
			continue
		}
		fmt.Printf("Duplicate Found! [%s <-> %s] Similarity: %.2f%%\n", res.RecordA, res.RecordB, res.Score*100)
		// Broadcast to Dashboard via WebSocket
		srv.BroadcastDiscovery(res)
	}
	if unknown > 0 {
		fmt.Printf("%d more pairs match, but have a record with no patient. The export lists them as \"Patient unknown\".\n", unknown)
	}

	// 6. Hierarchical Metadata (Phase 2), on demo studies: CSV files hold no imaging metadata
	if len(files) == 0 {
		fmt.Println("\nChecking Hierarchical Metadata...")
		src := &source.MockSource{}
		imageSetA, _ := src.FetchMetadata("PAT001")
		imageSetB, _ := src.FetchMetadata("PAT001-CONFLICT")

		metaDetector := detect.MetadataDetector{}
		metaResults := metaDetector.CompareStudies(imageSetA, imageSetB)
		for _, res := range metaResults {
			if res.IsDuplicate {
				fmt.Printf("Hierarchy Match! [%s <-> %s] Similarity: %.2f%%\n", res.RecordA, res.RecordB, res.Score*100)
				store.PutDuplicate(res)
				srv.BroadcastDiscovery(res)
			}
		}
	}

	fmt.Println("\nEngine is running. Dashboard active at http://localhost:8089")
	fmt.Println("Press Ctrl+C to terminate.")
	select {} // Keep running for the dashboard
}

func distribute(natsURL string, records []types.Record, handle func(types.SimilarityResult)) bool {
	natsOrch, err := detect.NewNatsOrchestrator(natsURL)
	if err != nil {
		fmt.Printf("\nNATS not available at %s, running locally only: %v\n", natsURL, err)
		return false
	}
	if !natsOrch.HasWorker() {
		fmt.Printf("\nNATS found at %s, but no free worker. Running locally only.\n", natsURL)
		natsOrch.Close()
		return false
	}
	fmt.Printf("\nNATS found at %s. Distributing jobs...\n", natsURL)
	// Subscribe before publishing jobs: DeliverNew skips results sent earlier.
	if err := natsOrch.SubscribeResults(handle); err != nil {
		fmt.Printf("Could not subscribe to worker results, running locally: %v\n", err)
		natsOrch.Close()
		return false
	}
	if err := natsOrch.PublishJobs(records); err != nil {
		fmt.Printf("Publishing jobs failed, running locally: %v\n", err)
		natsOrch.Close()
		return false
	}
	return true
}

func handleResults(store storage.Store, srv *server.Server) func(types.SimilarityResult) {
	noted := false
	return func(res types.SimilarityResult) {
		store.PutDuplicate(res)
		if res.PatientUnknown {
			if !noted {
				fmt.Println("Some pairs match, but have a record with no patient. The export lists them as \"Patient unknown\".")
				noted = true
			}
			return
		}
		fmt.Printf("Worker result! [%s <-> %s] Similarity: %.2f%%\n", res.RecordA, res.RecordB, res.Score*100)
		srv.BroadcastDiscovery(res)
	}
}

// loadFiles reads the records of all the CSV files, to be compared as one set.
func loadFiles(paths []string) ([]types.Record, error) {
	sources, err := source.NewCsvSources(paths)
	if err != nil {
		return nil, err
	}
	var records []types.Record
	for i, src := range sources {
		fetched, err := src.FetchRecords()
		if err != nil {
			return nil, err
		}
		fmt.Printf("Fetched %d records from %s.\n", len(fetched), paths[i])
		records = append(records, fetched...)
	}
	return records, nil
}

// loadDemo reads the built-in demonstration records through the SQL source.
func loadDemo() ([]types.Record, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()

	db.Exec("CREATE TABLE records (id TEXT, source TEXT, patient_name TEXT, record_text TEXT)")
	db.Exec("INSERT INTO records VALUES ('REC001', 'MySQL', 'John Doe', 'ASA 81mg')")
	db.Exec("INSERT INTO records VALUES ('REC002', 'MongoDB', 'John Doe', 'Aspirin 81 mg')")
	db.Exec("INSERT INTO records VALUES ('REC003', 'CSV', 'Jane Smith', 'HCTZ 25 milligram')")
	db.Exec("INSERT INTO records VALUES ('REC004', 'SQL', 'Jane Smith', 'Hydrochlorothiazide 25mg')")
	db.Exec("INSERT INTO records VALUES ('REC005', 'Postgres', 'Bob Wilson', 'Metformin 500mg')")
	db.Exec("INSERT INTO records VALUES ('REC006', 'Dicom', 'Bob Wilson', 'Glucophage 500 mg')")
	db.Exec("INSERT INTO records VALUES ('REC007', 'Excel', 'Alice Brown', 'Lisinopril 10mg')")
	db.Exec("INSERT INTO records VALUES ('REC008', 'Redis', 'Alice Brown', 'Prinivil 10 mg')")
	db.Exec("INSERT INTO records VALUES ('REC009', 'Oracle', 'Charlie Davis', 'Atorvastatin 20mg')")
	db.Exec("INSERT INTO records VALUES ('REC010', 'FHIR', 'Charlie Davis', 'Lipitor 20 mg')")
	db.Exec("INSERT INTO records VALUES ('REC011', 'S3', 'Eve Miller', 'Amoxicillin 500mg')")
	db.Exec("INSERT INTO records VALUES ('REC012', 'GCS', 'Eve Miller', 'Amoxil 500 mg')")
	db.Exec("INSERT INTO records VALUES ('REC013', 'Local', 'Frank White', 'Ibuprofen 400mg')")
	db.Exec("INSERT INTO records VALUES ('REC014', 'Cloud', 'Frank White', 'Advil 400 mg')")
	db.Exec("INSERT INTO records VALUES ('REC015', 'Legacy', 'Grace Hopper', 'Warfarin 5mg TAB')")
	db.Exec("INSERT INTO records VALUES ('REC016', 'Web', 'Grace Hopper', 'Warfarin 5 mg tablet')")
	db.Exec("INSERT INTO records VALUES ('REC017', 'API', 'Alan Turing', 'Atorvastatin 40mg')")
	db.Exec("INSERT INTO records VALUES ('REC018', 'App', 'Alan Turing', 'Atorvastaten 40 mg')")
	db.Exec("INSERT INTO records VALUES ('REC019', 'CSV2', 'Ada Lovelace', 'Metoprolol 25mg')")
	db.Exec("INSERT INTO records VALUES ('REC020', 'DB2', 'Ada Lovelace', 'Metoprolol Tartrate 25mg')")

	sqlSource := source.NewSqlSource(db, "records")
	records, err := sqlSource.FetchRecords()
	if err != nil {
		return nil, err
	}
	fmt.Printf("Fetched %d records via SQLSource.\n", len(records))
	return records, nil
}
