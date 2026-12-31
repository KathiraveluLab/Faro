package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"faro/internal/pkg/detect"
	"faro/internal/pkg/types"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

func startNATS(t *testing.T) (string, nats.JetStreamContext) {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server did not start")
	}
	t.Cleanup(s.Shutdown)
	return s.ClientURL(), connect(t, s.ClientURL())
}

func connect(t *testing.T, url string) nats.JetStreamContext {
	t.Helper()
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	return js
}

func startWorker(t *testing.T, url string) (stop func()) {
	t.Helper()
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	if err := detect.EnsureStream(js); err != nil {
		t.Fatal(err)
	}
	sub, err := js.PullSubscribe(detect.JobSubject, "faro-worker")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		orchestrator := detect.NewOrchestrator(detect.Levenshtein{}, detect.NewClinicalNormalizer(), 1)
		for !nc.IsClosed() {
			msgs, err := sub.Fetch(1, nats.MaxWait(time.Second))
			if err != nil {
				continue
			}
			var job detect.Job
			json.Unmarshal(msgs[0].Data, &job)
			for _, res := range orchestrator.RunJob(job, func() {}) {
				data, _ := json.Marshal(res)
				js.PublishMsg(&nats.Msg{Subject: detect.ResultSubject, Header: msgs[0].Header, Data: data})
			}
			msgs[0].Ack()
		}
	}()
	stop = func() {
		nc.Close()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func jobsLeft(t *testing.T, js nats.JetStreamContext) uint64 {
	t.Helper()
	info, err := js.StreamInfo(detect.JobStreamName)
	if err != nil {
		t.Fatal(err)
	}
	return info.State.Msgs
}

func matchingRecords(n int) []types.Record {
	records := make([]types.Record, n)
	for i := range records {
		records[i] = types.Record{ID: fmt.Sprint(i), Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81mg"}}
	}
	return records
}

func TestDistributeToConnectedWorker(t *testing.T) {
	url, _ := startNATS(t)
	startWorker(t, url)

	results := make(chan types.SimilarityResult, 100)
	if !distribute(url, matchingRecords(5), func(res types.SimilarityResult) { results <- res }) {
		t.Fatal("distribute = false with a worker connected, want true")
	}
	seen := map[string]bool{}
	for range 10 {
		select {
		case res := <-results:
			seen[res.RecordA+"-"+res.RecordB] = true
		case <-time.After(10 * time.Second):
			t.Fatalf("got %d of 10 pairs", len(seen))
		}
	}
	if len(seen) != 10 {
		t.Errorf("got %d different pairs, want 10", len(seen))
	}
}

func TestDistributeLeavesScanToMaster(t *testing.T) {
	noResults := func(res types.SimilarityResult) { t.Errorf("unexpected result %+v", res) }

	t.Run("no NATS", func(t *testing.T) {
		if distribute("nats://127.0.0.1:1", matchingRecords(3), noResults) {
			t.Error("distribute = true, want false")
		}
	})
	t.Run("no worker", func(t *testing.T) {
		url, js := startNATS(t)
		if distribute(url, matchingRecords(3), noResults) {
			t.Error("distribute = true, want false")
		}
		if n := jobsLeft(t, js); n != 0 {
			t.Errorf("%d jobs left for a later worker, want 0", n)
		}
	})
	t.Run("worker stopped", func(t *testing.T) {
		url, js := startNATS(t)
		stop := startWorker(t, url)
		for {
			info, err := js.ConsumerInfo(detect.JobStreamName, "faro-worker")
			if err != nil {
				t.Fatal(err)
			}
			if info.NumWaiting > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		stop()
		if distribute(url, matchingRecords(3), noResults) {
			t.Error("distribute = true, want false")
		}
		if n := jobsLeft(t, js); n != 0 {
			t.Errorf("%d jobs left for a later worker, want 0", n)
		}
	})
	t.Run("record too big", func(t *testing.T) {
		url, js := startNATS(t)
		startWorker(t, url)
		records := matchingRecords(3)
		records[2].Attributes["name"] = strings.Repeat("x", 600_000)
		if distribute(url, records, noResults) {
			t.Error("distribute = true, want false")
		}
		if n := jobsLeft(t, js); n != 0 {
			t.Errorf("%d jobs were sent, want 0", n)
		}
	})
}
