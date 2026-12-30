package detect

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const (
	lshBenchBands   = 32
	lshBenchRows    = 4
	lshBenchCutoff  = 0.50 // MinHash signature similarity, not exact Jaccard
	lshBenchSeed    = 86
	lshBenchShingle = 3
)

type lshBenchDocument struct {
	id, text string
	family   int // synthetic ground truth: variants of the same source
}

func lshBenchCorpus(n, clusterSize int) []lshBenchDocument {
	rng := rand.New(rand.NewSource(lshBenchSeed))
	pick := func(values ...string) string { return values[rng.Intn(len(values))] }
	report := func() string {
		return pick("ultrasound survey", "radiograph series", "contrast CT", "follow-up MRI", "screening mammogram", "nuclear medicine scan") + ": " +
			pick("left ankle", "pelvic cavity", "right shoulder", "cervical spine", "upper abdomen", "chest wall", "both knees", "left wrist") + ". " +
			pick("no acute fracture", "small fluid collection", "stable alignment", "mild soft tissue swelling", "no focal lesion", "scattered calcifications", "moderate joint effusion", "preserved joint space") + ". " +
			pick("margins are indistinct", "limited by motion", "best seen on the lateral view", "unchanged from prior study", "incidental finding", "images acquired supine", "no secondary findings", "series reviewed in full") + ". " +
			pick("review after therapy", "routine annual assessment", "correlate with examination", "comparison study unavailable", "discuss at next visit", "repeat imaging if symptoms persist", "no further imaging indicated", "refer for specialist review") + "."
	}
	// Sample source reports without replacement so an unrelated family is
	// never an exact copy by construction.
	used := make(map[string]bool, n)
	newReport := func() string {
		for {
			text := report()
			if !used[text] {
				used[text] = true
				return text
			}
		}
	}

	docs := make([]lshBenchDocument, 0, n)
	add := func(text string, family int) {
		docs = append(docs, lshBenchDocument{fmt.Sprintf("doc-%05d", len(docs)), text, family})
	}
	// Ten percent of documents are pairs derived from a common source. Each
	// pair includes either a small insertion or a longer inserted note.
	for len(docs) < n/10 {
		family, text := len(docs), newReport()
		add(text, family)
		if rng.Intn(2) == 0 {
			add(strings.Replace(text, ": ", ": additional views of ", 1), family)
		} else {
			add("Preliminary review requested; findings relayed to the referring clinician. "+text, family)
		}
	}
	// A large family of almost identical reports stress-tests dense buckets.
	if clusterSize > 0 {
		family, text := len(docs), newReport()
		for i := 0; i < clusterSize; i++ {
			add(fmt.Sprintf("%s Appendix %03d.", text, i), family)
		}
	}
	for len(docs) < n {
		add(newReport(), len(docs))
	}
	return docs
}

func lshBenchBuild(tb testing.TB, docs []lshBenchDocument, signatures [][]uint64) *LSH {
	tb.Helper()
	index := NewLSH(lshBenchBands, lshBenchRows)
	for i, doc := range docs {
		if err := index.Add(doc.id, signatures[i]); err != nil {
			tb.Fatal(err)
		}
	}
	return index
}

func lshBenchExhaustive(signatures [][]uint64) int {
	matches := 0
	for i, sig := range signatures {
		for _, other := range signatures[i+1:] {
			if SignatureSimilarity(sig, other) >= lshBenchCutoff {
				matches++
			}
		}
	}
	return matches
}

func lshBenchVerify(pairs [][2]string, byID map[string]int, signatures [][]uint64) int {
	matches := 0
	for _, pair := range pairs {
		if SignatureSimilarity(signatures[byID[pair[0]]], signatures[byID[pair[1]]]) >= lshBenchCutoff {
			matches++
		}
	}
	return matches
}

func BenchmarkBatchLSH(b *testing.B) {
	for _, workload := range []struct {
		name          string
		docs, cluster int
		runExhaustive bool
	}{
		{"paired", 1000, 0, true},
		{"paired", 5000, 0, false},
		{"clustered", 1000, 200, true},
	} {
		b.Run(fmt.Sprintf("%s/docs=%d", workload.name, workload.docs), func(b *testing.B) {
			docs := lshBenchCorpus(workload.docs, workload.cluster)
			m := NewMinHash(lshBenchBands*lshBenchRows, lshBenchShingle)
			signatures := make([][]uint64, len(docs))
			byID := make(map[string]int, len(docs))
			for i, doc := range docs {
				signatures[i] = m.Signature(doc.text)
				byID[doc.id] = i
			}

			b.Run("Signatures", func(b *testing.B) {
				out := make([][]uint64, len(docs))
				b.ReportAllocs()
				for b.Loop() {
					for i, doc := range docs {
						out[i] = m.Signature(doc.text)
					}
				}
			})
			b.Run("Build", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					lshBenchBuild(b, docs, signatures)
				}
			})
			b.Run("CandidatePairs", func(b *testing.B) {
				index := lshBenchBuild(b, docs, signatures)
				var pairs [][2]string
				b.ReportAllocs()
				for b.Loop() {
					pairs = index.CandidatePairs()
				}
				labeledTotal, labeledCandidates := 0, 0
				familySizes := make(map[int]int)
				for _, doc := range docs {
					labeledTotal += familySizes[doc.family]
					familySizes[doc.family]++
				}
				for _, pair := range pairs {
					if docs[byID[pair[0]]].family == docs[byID[pair[1]]].family {
						labeledCandidates++
					}
				}
				total := len(docs) * (len(docs) - 1) / 2
				b.ReportMetric(float64(len(pairs)), "candidates/op")
				b.ReportMetric(100*float64(len(pairs))/float64(total), "all-pairs-%")
				b.ReportMetric(100*float64(labeledCandidates)/float64(labeledTotal), "label-recall-%")
			})
			b.Run("Indexed", func(b *testing.B) {
				matches := 0
				b.ReportAllocs()
				for b.Loop() {
					index := lshBenchBuild(b, docs, signatures)
					matches = lshBenchVerify(index.CandidatePairs(), byID, signatures)
				}
				b.ReportMetric(float64(matches), "matches/op")
				if workload.runExhaustive {
					baseline := lshBenchExhaustive(signatures)
					if baseline == 0 {
						b.Fatal("expected at least one match in exhaustive baseline")
					}
					b.ReportMetric(100*float64(matches)/float64(baseline), "baseline-recall-%")
				}
			})
			if workload.runExhaustive {
				b.Run("Exhaustive", func(b *testing.B) {
					matches := 0
					b.ReportAllocs()
					for b.Loop() {
						matches = lshBenchExhaustive(signatures)
					}
					b.ReportMetric(float64(matches), "matches/op")
				})
			}
		})
	}
}
