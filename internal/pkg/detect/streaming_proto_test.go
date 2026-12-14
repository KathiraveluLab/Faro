package detect

import (
	"fmt"
	"image"
	"image/color"
	"math/rand"
	"sync"
	"testing"

	"faro/internal/pkg/types"
)

func TestStreamingLSHEdgeCasesAndWindowEviction(t *testing.T) {
	t.Run("reinsert_updates_without_duplicate_bucket_entries", func(t *testing.T) {
		idx := NewStreamingLSH(StreamingLSHConfig{Bands: 16, Rows: 4, ShingleSize: 3})
		idx.Insert("rec-1", "aspirin 81mg tab")
		if got := idx.Insert("rec-1", "aspirin 81mg tab"); len(got) != 0 {
			t.Fatalf("re-inserting rec-1 returned %v, want empty", got)
		}
		if idx.Len() != 1 {
			t.Fatalf("Len = %d, want 1", idx.Len())
		}
		if got := idx.BucketEntries(); got != 16 {
			t.Fatalf("BucketEntries = %d, want 16 (1 entry * 16 bands)", got)
		}
	})

	t.Run("sliding_window_bounds_memory_and_evicts_oldest", func(t *testing.T) {
		const windowSize = 50
		const bands = 16
		idx := NewStreamingLSH(StreamingLSHConfig{
			Bands:       bands,
			Rows:        4,
			ShingleSize: 3,
			WindowSize:  windowSize,
		})

		idx.Insert("oldest", "metformin 500mg tab")
		for i := 0; i < 200; i++ {
			idx.Insert(fmt.Sprintf("stream-%03d", i), fmt.Sprintf("atorvastatin %dmg cap %03d", 10+i%40, i))
		}

		if got := idx.Len(); got != windowSize {
			t.Fatalf("Len = %d, want %d", got, windowSize)
		}
		if got := idx.BucketEntries(); got != windowSize*bands {
			t.Fatalf("BucketEntries = %d, want %d", got, windowSize*bands)
		}
		// "oldest" was evicted long ago, so an identical record should not match it.
		if got := idx.Insert("fresh-metformin", "metformin 500mg tab"); len(got) != 0 {
			t.Fatalf("expected evicted oldest record not to match, got %v", got)
		}
	})

	t.Run("concurrent_inserts_race_free", func(t *testing.T) {
		idx := NewStreamingLSH(StreamingLSHConfig{
			Bands:       32,
			Rows:        4,
			ShingleSize: 3,
			WindowSize:  200,
			MinJaccard:  0.4,
		})

		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for i := 0; i < 50; i++ {
					id := fmt.Sprintf("w%d-r%d", worker, i)
					text := fmt.Sprintf("lisinopril %dmg tab %02d", 10+(i%3)*10, i%10)
					idx.Insert(id, text)
				}
			}(g)
		}
		wg.Wait()

		if got := idx.Len(); got != 200 {
			t.Fatalf("Len after concurrent inserts = %d, want 200", got)
		}
		if got := idx.BucketEntries(); got != 200*32 {
			t.Fatalf("BucketEntries = %d, want %d", got, 200*32)
		}
	})
}

func plantedClinicalRecords(bases int) []types.Record {
	rng := rand.New(rand.NewSource(1))
	drugs := []string{
		"atorvastatin", "metformin", "lisinopril", "amoxicillin", "omeprazole",
		"simvastatin", "losartan", "gabapentin", "sertraline", "levothyroxine",
		"amlodipine", "metoprolol", "aspirin", "acetaminophen", "hydrochlorothiazide",
	}
	acronyms := map[string]string{"aspirin": "ASA", "acetaminophen": "APAP", "hydrochlorothiazide": "HCTZ"}
	doses := []int{5, 10, 20, 25, 40, 50, 81, 100, 250, 500}
	forms := []string{"tab", "cap", "tablet", "oral solution"}

	var records []types.Record
	add := func(name string) {
		records = append(records, types.Record{
			ID:         fmt.Sprintf("P%04d", len(records)),
			Attributes: map[string]string{"name": name},
		})
	}
	for range bases {
		drug := drugs[rng.Intn(len(drugs))]
		dose := doses[rng.Intn(len(doses))]
		form := forms[rng.Intn(len(forms))]

		typo := []byte(drug)
		typo[rng.Intn(len(typo))] = byte('a' + rng.Intn(26))

		add(fmt.Sprintf("%s %dmg %s", drug, dose, form))
		add(fmt.Sprintf("%s %d mg %s", typo, dose, form))
		add(fmt.Sprintf("%s  %d milligram  %s", drug, dose, form))
		if ac, ok := acronyms[drug]; ok {
			add(fmt.Sprintf("%s %dmg %s", ac, dose, form))
		}
	}
	return records
}

func TestStreamingLSHRecall(t *testing.T) {
	records := plantedClinicalRecords(200)
	norm := NewClinicalNormalizer()
	measure := Levenshtein{}

	truth := len(NewOrchestrator(measure, norm, 4).Run(records))
	if truth == 0 {
		t.Fatal("ground truth has 0 pairs")
	}

	cfg := StreamingLSHConfig{Bands: 32, Rows: 4, ShingleSize: 3, MinJaccard: 0.35}
	got, candidates := RunStreamingLSH(records, norm, measure, cfg, 4)

	totalPairs := len(records) * (len(records) - 1) / 2
	recall := float64(len(got)) / float64(truth)
	t.Logf("records=%d truth=%d found=%d candidates=%d (%.2f%% of %d pairs) recall=%.4f",
		len(records), truth, len(got), candidates, 100*float64(candidates)/float64(totalPairs), totalPairs, recall)

	if recall < 0.95 {
		t.Fatalf("recall = %.4f, want >= 0.95", recall)
	}
	if candidates > totalPairs*10/100 {
		t.Fatalf("candidates = %d (%.2f%%), want <= 10%% of pairs", candidates, 100*float64(candidates)/float64(totalPairs))
	}
}

func makeSyntheticImage(seed int64, brightnessDelta int, noiseAmp int, altPattern bool) *image.RGBA {
	const w, h = 64, 64
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(seed))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var val int
			if !altPattern {
				// Two off-center bright anatomical-like regions on a dark background
				d1 := (x-20)*(x-20) + (y-24)*(y-24)
				d2 := (x-46)*(x-46) + (y-40)*(y-40)
				val = 220 - d1/6 + (160 - d2/8)
			} else {
				// Distinct diagonal wave + opposite corner structure
				d := (x-50)*(x-50) + (y-14)*(y-14)
				val = 240 - d/5 + ((x+y)/8%2)*80
			}
			val += brightnessDelta
			if noiseAmp > 0 {
				val += rng.Intn(2*noiseAmp+1) - noiseAmp
			}
			if val < 0 {
				val = 0
			} else if val > 255 {
				val = 255
			}
			c := uint8(val)
			img.SetRGBA(x, y, color.RGBA{R: c, G: c, B: c, A: 255})
		}
	}
	return img
}

func TestImageDHashBurstClustering(t *testing.T) {
	baseImg := makeSyntheticImage(1, 0, 0, false)
	burstBright := makeSyntheticImage(2, 15, 0, false)
	burstNoisy := makeSyntheticImage(3, -8, 4, false)
	distinctImg := makeSyntheticImage(4, 0, 0, true)

	hBase := DHash(baseImg)
	hBright := DHash(burstBright)
	hNoisy := DHash(burstNoisy)
	hDistinct := DHash(distinctImg)

	if d := HammingDistance(hBase, hBright); d > 2 {
		t.Fatalf("burst brightness HammingDistance = %d, want <= 2", d)
	}
	if d := HammingDistance(hBase, hNoisy); d > 4 {
		t.Fatalf("burst noisy HammingDistance = %d, want <= 4", d)
	}
	if d := HammingDistance(hBase, hDistinct); d < 15 {
		t.Fatalf("distinct image HammingDistance = %d, want >= 15", d)
	}

	idx := NewImageHashIndex()
	if m := idx.Insert("frame-0", hBase, 4); len(m) != 0 {
		t.Fatalf("first insert matched %v", m)
	}
	if m := idx.Insert("frame-1-bright", hBright, 4); len(m) != 1 || m[0].ID != "frame-0" {
		t.Fatalf("bright burst matches = %v, want [frame-0]", m)
	}
	if m := idx.Insert("frame-2-noisy", hNoisy, 4); len(m) < 1 {
		t.Fatalf("noisy burst expected match, got %v", m)
	}
	if m := idx.Insert("unrelated-scan", hDistinct, 4); len(m) != 0 {
		t.Fatalf("distinct image falsely matched %v", m)
	}
}

func TestExtractNovelSpansCopyForwardNote(t *testing.T) {
	yesterday := "68yo male admitted for CHF exacerbation. " +
		"Vitals stable with Temp 98.6 F and BP 124/78. " +
		"Continuing lisinopril 10mg daily and furosemide 40mg IV. " +
		"Labs notable for Cr 1.2 mg/dL and K 4.1. " +
		"Lungs with mild bibasilar crackles."

	today := "68yo male admitted for CHF exacerbation. " +
		"Vitals stable with temp 98.6 F and BP 124/78. " +
		"Continuing lisinopril 10mg daily and furosemide 40mg IV. " +
		"New onset atrial fibrillation; started apixaban 5mg BID. " +
		"Labs notable for Cr 1.2 mg/dL and K 4.1. " +
		"Lungs with mild bibasilar crackles."

	delta := ExtractNovelSpans(yesterday, today)
	if delta.TotalIncoming != 6 || delta.DuplicateSpans != 5 {
		t.Fatalf("got TotalIncoming=%d DuplicateSpans=%d, want 6 and 5", delta.TotalIncoming, delta.DuplicateSpans)
	}
	if len(delta.NovelSpans) != 1 || delta.NovelSpans[0] != "New onset atrial fibrillation; started apixaban 5mg BID" {
		t.Fatalf("NovelSpans = %q, want only the new AFib sentence", delta.NovelSpans)
	}
}

func BenchmarkOrchestratorVsStreamingLSH(b *testing.B) {
	norm := NewClinicalNormalizer()
	measure := Levenshtein{}

	for _, n := range []int{1000, 5000, 10000} {
		records := synthRecords(n)
		truth := len(NewOrchestrator(measure, norm, 4).Run(records))

		b.Run(fmt.Sprintf("records=%d/all-pairs", n), func(b *testing.B) {
			o := NewOrchestrator(measure, norm, 4)
			b.ReportAllocs()
			for range b.N {
				o.Run(records)
			}
		})

		b.Run(fmt.Sprintf("records=%d/streaming-lsh", n), func(b *testing.B) {
			cfg := StreamingLSHConfig{Bands: 32, Rows: 4, ShingleSize: 3, MinJaccard: 0.35}
			b.ReportAllocs()
			var got []types.SimilarityResult
			var cands int
			for range b.N {
				got, cands = RunStreamingLSH(records, norm, measure, cfg, 4)
			}
			totalPairs := n * (n - 1) / 2
			b.ReportMetric(float64(cands), "candidates")
			b.ReportMetric(100*float64(cands)/float64(totalPairs), "%pairs")
			b.ReportMetric(float64(len(got))/float64(truth), "recall")
		})
	}
}

func BenchmarkStreamingWindowInsert(b *testing.B) {
	records := synthRecords(5000)
	norm := NewClinicalNormalizer()
	names := make([]string, len(records))
	for i, r := range records {
		names[i] = norm.Normalize(r.Attributes["name"])
	}

	idx := NewStreamingLSH(StreamingLSHConfig{
		Bands:       32,
		Rows:        4,
		ShingleSize: 3,
		WindowSize:  1000,
		MinJaccard:  0.35,
	})
	// Warm up the sliding window to steady state.
	for i := 0; i < 1000; i++ {
		idx.Insert(records[i].ID, names[i])
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		idx.Insert(fmt.Sprintf("ev-%d", i), names[(1000+i)%len(records)])
	}
}

func BenchmarkDHashAndIndex(b *testing.B) {
	img := makeSyntheticImage(42, 0, 2, false)
	b.Run("dhash_64x64", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			_ = DHash(img)
		}
	})
	b.Run("index_insert_1000_frames", func(b *testing.B) {
		rng := rand.New(rand.NewSource(7))
		hashes := make([]uint64, 1000)
		for i := range hashes {
			hashes[i] = rng.Uint64()
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			idx := NewImageHashIndex()
			for i, h := range hashes {
				idx.Insert(fmt.Sprintf("img-%d", i), h, 3)
			}
		}
	})
}

func BenchmarkExtractNovelSpans(b *testing.B) {
	base := "68yo male admitted for CHF exacerbation. Vitals stable with Temp 98.6 F and BP 124/78. " +
		"Continuing lisinopril 10mg daily and furosemide 40mg IV. Labs notable for Cr 1.2 mg/dL and K 4.1. " +
		"Lungs with mild bibasilar crackles. Plan to continue diuresis and trend daily weights."
	incoming := base + " New onset atrial fibrillation; started apixaban 5mg BID."

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ExtractNovelSpans(base, incoming)
	}
}
