# Batch LSH benchmark

Run from the repository root:

```sh
go test ./internal/pkg/detect -run '^$' -bench '^BenchmarkBatchLSH$' -benchmem -benchtime=3x -count=3 -cpu=1
```

The benchmark generates short synthetic clinical-style reports with a fixed seed and no patient data. In the paired workload, 10% of documents are split into source/variant pairs with small or larger text insertions. The clustered workload also includes one family of 200 nearly identical reports to stress dense buckets. Different sources can still share substantial wording because this is a templated corpus, not a representative clinical dataset.

Each benchmark operation processes one batch. `Signatures` measures MinHash separately (128 values, character trigrams). `Build` inserts precomputed signatures into a fresh 32-band × 4-row index. `CandidatePairs` times enumeration, deduplication, and sorting against an already-built index. `Indexed` times building the index, generating candidates, and counting pairs at or above a signature similarity of 0.50. `Exhaustive` counts matches at the same cutoff over all unordered pairs. The last two are comparable on the 1,000-document workloads; neither includes signature generation or fixture setup (including ID lookup preparation). The larger run skips the quadratic baseline to keep the benchmark short.

- `all-pairs-%` is the percentage of all possible pairs passed to verification.
- `label-recall-%` is the percentage of same-source pairs present among the candidates **before** applying the score cutoff. The dense family contributes many more pairs than the two-document families.
- `baseline-recall-%` is the percentage of exhaustive, above-cutoff matches recovered by `Indexed`. It measures loss from LSH filtering, not clinical accuracy.
- `B/op` and `allocs/op` measure total allocation per batch, **not** peak or retained memory.

## Example results

Go 1.27.5, Linux/amd64, Intel Core i5-1245U, one logical processor available to the Go scheduler (`-cpu=1`). Timing and allocation figures are medians of three runs, rounded.

| Workload | Candidates (% of all pairs) | Label recall | Baseline recall | Indexed | Exhaustive | Indexed allocations (MiB/op) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Paired, 1,000 | 24,756 (4.96%) | 100% | 95.80% | 64 ms | 101 ms | 6.9 |
| Paired, 5,000 | 632,386 (5.06%) | 99.60% | — | 1,769 ms | — | 125.9 |
| Clustered, 1,000 | 41,289 (8.27%) | 100% | 99.54% | 133 ms | 117 ms | 10.4 |

For the 5,000-document batch, candidate enumeration allocated about 115.4 MiB per operation, versus 10.5 MiB for the index build. Fewer comparisons do not guarantee lower runtime or lower memory use.

## Timing stability and allocation profile

A follow-up on the same host used nine repetitions of five batches each. The machine was not isolated from other workloads. Times below are medians with the observed min–max ranges, not confidence intervals.

```sh
go test ./internal/pkg/detect -run '^$' \
  -bench '^BenchmarkBatchLSH$/^(paired|clustered)$/^docs=1000$/^(Indexed|Exhaustive)$' \
  -benchmem -benchtime=5x -count=9 -cpu=1
```

| Workload | Indexed, ms/batch | Exhaustive, ms/batch |
| --- | ---: | ---: |
| Paired, 1,000 | 52 (42–86) | 116 (96–163) |
| Clustered, 1,000 | 128 (113–154) | 101 (80–141) |

The paired workload was about 2.2× faster with LSH by median, and the observed ranges did not overlap. The clustered workload had overlapping ranges and showed no clear speedup from LSH despite verifying far fewer pairs.

To attribute allocations in the 5,000-document `CandidatePairs` case:

```sh
out=$(mktemp -d)
go test ./internal/pkg/detect -run '^$' \
  -bench '^BenchmarkBatchLSH$/^paired$/^docs=5000$/^CandidatePairs$' \
  -benchtime=3x -cpu=1 -memprofilerate=1 \
  -memprofile="$out/candidate.mem" -o "$out/detect.test"
go tool pprof -alloc_space -list='\(\*LSH\)\.CandidatePairs' \
  "$out/detect.test" "$out/candidate.mem"
```

Of the roughly 115.4 MiB allocated per call inside `CandidatePairs`, about 96.1 MiB (83%) came from inserting pairs into the deduplication map, and 19.3 MiB (17%) came from allocating the output slice. Sorting allocated negligible bytes; this profile does not measure its CPU cost. The profile shows cumulative allocation, not peak or retained memory.
