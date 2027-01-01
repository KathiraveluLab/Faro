# Faro architecture

This page describes how Faro works as of the current `main` branch. It only covers code that exists and runs today. The README explains how to install and run Faro, page explains how the parts fit together.

## What Faro does

Faro reads medical records from a source, compares them in pairs, and reports the pairs that look like the same record entered twice. A person then reviews each pair in a web dashboard and marks it as resolved.

A record is a patient name plus a line of text, such as `Aspirin 81 mg`. Two records are only matched when they name the same patient. "ASA 81mg" and "Aspirin 81 mg" match; "Aspirin 81 mg" and "Aspirin 325 mg" do not.

## Repository layout

| Path | Purpose |
| :---- | :---- |
| `cmd/faro` | The master: loads records, runs the scan, serves the dashboard. |
| `cmd/worker` | A worker that compares record pairs sent over NATS. |
| `internal/pkg/types` | `Record`, `SimilarityResult` and the imaging hierarchy types. |
| `internal/pkg/source` | Where records come from (SQL, CSV, mock data, TCIA). |
| `internal/pkg/detect` | Normalizing, comparing, and the two orchestrators. |
| `internal/pkg/storage` | The `Store` interface with an in-memory and a BadgerDB implementation. |
| `internal/pkg/server` | The dashboard, its HTTP API and the WebSocket feed. |
| `docs/` | Benchmark notes. |

## Data model

`types.Record` has an `ID`, a `Source` (the system the record came from) and an `Attributes` map. The comparison reads two attributes:

- `name`: the text to compare, for example `Aspirin 81 mg`.  
- `patient`: the patient's name.

`types.SimilarityResult` is what a comparison produces: the two record IDs, a `Score` from 0 to 1, the `Algorithm` name, `IsDuplicate`, `Resolved`, and `PatientUnknown`. Results about imaging studies also carry the study's metadata as JSON.

## Sources

A source implements `source.Source`: `FetchRecords()` returns text records and `FetchMetadata(patientID)` returns imaging metadata. The SQL, CSV and TCIA adapters provide one of the two and return an error for the other. `MockSource` provides both.

- `SqlSource` reads `id`, `source`, `patient_name` and `record_text` from a table. It rejects empty and repeated IDs. The demo uses it on an in-memory SQLite database with 20 built-in records.  
- `CsvSource` reads the same four columns from a CSV file (`source` is optional). It accepts commas, semicolons or tabs, and a UTF-8 file with or without a byte order mark. A bad row stops the load with an error naming the line. Each record ID is prefixed with the file name, so `north/1` and `south/1` stay different.  
- `MockSource` returns hard-coded imaging metadata for the demo.  
- `TciaSource` fetches imaging metadata from The Cancer Imaging Archive REST API.

## How two records are compared

1. **Normalize.** `ClinicalNormalizer` trims the text, expands the acronyms `ASA`, `APAP` and `HCTZ` (whole words only), lowercases it, and rewrites units to a short form (`500 milligrams` becomes `500mg`). A text that is only one of five demo brand names and a dose, such as `Lipitor 20 mg`, is rewritten with the generic name.  
2. **Prepare.** `detect.Prepare` does the normalizing and finds the doses in the text once per record, so a pair comparison does no repeated work.  
3. **Score.** `PreparedRecord.Score` returns 0 when either record has no text, or when both name a patient and the names differ (ignoring case). When both texts hold doses with units and the amounts differ (`10mg` against `20mg`), it also returns 0\. Doses are compared in order, and the same amount in another unit counts as the same (`1g` and `1000mg`). Otherwise the score is the Levenshtein similarity of the normalized texts, with their doses written the same way: `1 - distance / length of the longer text`, counted in characters.  
4. **Report.** A pair scores as a duplicate when the score is above 0.8.

If either record has no patient (an empty field, or `n/a`, `na`, `none`, `null` or `unknown`), the pair is still reported, but with `PatientUnknown` set and `IsDuplicate` false. The dashboard counts these separately and does not broadcast them.

## Imaging metadata

`MetadataDetector.CompareStudies` compares two patients' imaging records. It pairs studies with the same `StudyInstanceUID`, then scores the pair by the overlap of their series UIDs (shared series divided by all distinct series). A pair with an overlap above 0.5 is marked as a duplicate. The master runs this on the built-in demo studies, and only in demo mode. It does not read image files, only the study and series metadata.

## Running on one machine

`go run cmd/faro/main.go` (from the repository root) does the following:

1. Creates a `MemoryStore` and starts the dashboard on port 8089\.  
2. Loads records from the CSV files named on the command line, or the demo records if none are given, and stores them.  
3. Runs `detect.Orchestrator` with four goroutines. Each goroutine takes the next record and compares it with every record after it, so each pair is compared once. Every match goes to the store, and matches with a known patient are also pushed to the dashboard.  
4. Compares the demo imaging studies (demo mode only).  
5. Tries to connect to NATS (see below), then keeps running for the dashboard.

## Running with workers

If a NATS server with JetStream is reachable, the master also sends every pair to workers. The address is `NATS_URL`, or `nats://127.0.0.1:4222` if it is not set. If there is no server, or JetStream is not enabled on it, the master prints a message and keeps the local results.

**Streams.** There are two JetStream streams:

- `FARO_JOBS` holds jobs, on the subject `faro.jobs`. It is a work queue, so a job is removed once a worker acknowledges it.  
- `FARO` holds results, on the subject `faro.results`.

Both the master and the worker create any stream that is missing when they start. If an older `FARO` stream still holds jobs, its jobs are removed and the stream is changed to hold results only.

**Master.** Each run has a random scan ID. The master subscribes to results first, because it only receives results published after it subscribes. Then it publishes one job per pair of records. A job is the JSON of the two records, with the scan ID in the `Faro-Scan-Id` header. The master ignores results carrying another scan ID, which keeps two scans on the same server apart.

**Worker.** `cmd/worker` pulls jobs one at a time through a durable consumer named `faro-worker`, so any number of workers share the queue. For each job it runs the same `Prepare` and `Score` as the local scan. If the score is above 0.8, it publishes a result to `faro.results` with the scan ID copied from the job. Then it acknowledges the job. The other cases:

- A job that cannot be decoded is terminated and not redelivered.  
- If publishing a result fails, the job is negatively acknowledged with a delay that doubles from one second up to 30 seconds, so it is tried again.  
- The worker keeps trying to reach NATS when it starts and after an outage.

The master always runs the local scan first. When workers are in use, a pair found by both is stored once, because the store keys a pair by its two IDs in sorted order.

The master and workers have to be upgraded together. See the note in the README.

`docker-compose.yaml` defines a NATS server with JetStream turned on, the master (dashboard on 8089\) and two workers.

## Storage

`storage.Store` has six methods: `PutRecord`, `GetRecord`, `ListRecords`, `PutDuplicate`, `GetDuplicates` and `Close`. Empty IDs are rejected. `PutDuplicate` keys a pair by its two IDs in sorted order, so (A, B) and (B, A) are the same pair. A pair that was marked as resolved stays resolved when it is found again.

- `MemoryStore` keeps everything in maps behind a mutex. This is what `cmd/faro` uses.  
- `BadgerStore` implements the same interface on BadgerDB (keys `rec:<id>` and `dup:<pair>`). `cmd/faro` does not create one, so Faro writes nothing to disk and its records and results are gone when it stops.

## Dashboard and API

The server (`internal/pkg/server`) listens on port 8089\. The static files come from `internal/pkg/server/assets`, a path relative to the working directory, so start the master from the repository root. The Dockerfile copies the files to the same relative path.

| Route | What it does |
| :---- | :---- |
| `/ws` | WebSocket. Each new duplicate is sent to every connected dashboard as JSON. |
| `/api/stats` | Counts: `total_records`, `duplicates`, `patient_unknown`, `resolved`. |
| `/api/duplicates` | All stored pairs. |
| `/api/resolve` | `POST` JSON `{"record_a": ..., "record_b": ...}` to mark a pair resolved. Returns 404 if the pair does not exist. |
| `/api/export` | A CSV report of all pairs. Cells that start with `=`, `+`, `-` or `@` are prefixed with `'` so a spreadsheet does not read them as formulas. |

## Code that is not used by a scan

These parts are in the repository and have tests, but neither the local orchestrator nor the workers call them:

- `MinHash` and `LSH` (`minhash.go`, `lsh.go`). They estimate text similarity and group similar texts into buckets. `docs/lsh-benchmark.md` shows how to run their benchmark.  
- `BadgerStore` (see Storage).  
- `TciaSource`, which `cmd/faro` does not create.  
- The `detect.Detector` interface, which no type implements.