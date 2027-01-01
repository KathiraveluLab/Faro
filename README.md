# Faro: A Middleware for Scalable Medical Imaging Data Warehouse Construction and Deduplication

## Overview

Faro is a high-performance near-duplicate detection engine designed for the construction of medical imaging data warehouses. Built in Go, it translates the research framework established in the MediCurator project into a scalable, cloud-native middleware.

Faro integrates data from heterogeneous sources, detects duplicates across multiple dimensions, and consolidates records into a unified warehouse.

## Research Basis

The core methodologies include:
- Similarity matrices for textual medical records.
- Hierarchical metadata comparison (Study/Series/Image) for binary medical archives.
- Distributed execution patterns for high-throughput processing.

## Features

- **Clinical Normalization Layer**: Automatically handles medical acronyms (e.g., ASA, HCTZ) and standardizes measurement units for high-precision matching.
- **Hierarchical Metadata Comparison**: Identifies duplicates in massive medical image archives by analyzing Study and Series hierarchies without processing raw binary files.
- **CSV Import**: Scans your own exports for duplicates, within one file and across files.
- **Hybrid Storage Layer**: Combines thread-safe in-memory processing with persistent Key-Value storage (BadgerDB) for resilient and scalable operations.
- **Go-Native Concurrency**: Leverages goroutines and channels for efficient, parallel duplicate scanning.

## Architecture

Faro is structured as modular Go packages:
- `internal/pkg/detect`: Detection algorithms and normalization logic.
- `internal/pkg/storage`: Storage implementations for in-memory and persistent KV stores.
- `internal/pkg/types`: Core medical data and imaging hierarchy models.

## Installation

### Prerequisites (Linux)

If the Go and Docker toolchains are missing in your environment, you can install them via the following commands:

```bash
# Install Go: the version in the "go" line of go.mod, or newer (https://go.dev/dl/).
# The golang-go package of many distributions is older than that.
sudo apt update

# Install Docker and Docker Compose
sudo apt install docker.io docker-compose
```

### Setup
```bash
# Clone the repository
git clone [repository-url]
cd Faro

# Initialize dependencies
go mod tidy
```

## Benchmarks

See [the batch LSH benchmark](docs/lsh-benchmark.md) for reproduction commands, allocation measurements, and results against exhaustive pair scoring.

## Execution

### Option 1: Single-Node (1-Click Demo)
This mode runs the Faro Master engine with an in-memory database and an embedded SQLite demonstration. It is ideal for verifying the core discovery logic and normalization.

```bash
go run cmd/faro/main.go
```
The **Resolution Dashboard** will be available at: `http://localhost:8089`

#### Scanning your own records
Pass one or more CSV files to scan them instead of the demo records. The records of all files are compared with each other, so duplicates between two exports are found as well as those within one.

```bash
go run cmd/faro/main.go north.csv south.csv
```

Each file needs a header row with these columns, in any order. Other columns are ignored.

| Column | Content |
| --- | --- |
| `id` | Unique within the file. |
| `patient_name` | Records that name different patients are never matched. |
| `record_text` | The text to compare, such as `Aspirin 81 mg`. |
| `source` | Optional: the system the record comes from. |

```csv
id,patient_name,record_text
1,John Doe,ASA 81mg
2,Jane Smith,Warfarin 5mg
```

Files must be UTF-8 (in Excel: *CSV UTF-8*) and can be separated by commas, semicolons or tabs. Results name a record by its file and ID, such as `north/1`. If a row cannot be used, Faro names the line and stops without scanning. If a NATS server is running, the records are also sent to it, as in distributed mode.

### Option 2: Distributed Mode (Resilient Cluster)
This mode uses NATS JetStream for persistent job distribution across multiple worker nodes.

### Running in Distributed Mode (Multi-Node)
To test the Faro cluster locally using Docker Compose:

1. **Build and Scale the Cluster**:
   ```bash
   docker-compose up -d --build
   docker-compose scale worker=3
   ```

2. **Run the Master Node**:
   The `main.go` entry point will detect the NATS server and begin distributing jobs to the pool of workers.
   ```bash
   go run cmd/faro/main.go
   ```

3. **Monitor Logs**:
   ```bash
   docker-compose logs -f worker
   ```

**Upgrading:** update the master and all workers together. The master ignores results without a scan ID, and older workers do not send one, so their matches would be missing without an error.

## Architecture
See [ARCHITECTURE.md](ARCHITECTURE.md) for how the parts fit together.

Faro is designed as a distributed middleware:
- **Master Node**: Fetches data from sources and orchestrates comparison jobs.
- **Worker Node**: Stateless nodes that perform computationally expensive similarity calculations.
- **NATS JetStream**: Provides a persistent, resilient messaging backbone for job distribution.
