package detect

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"faro/internal/pkg/types"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

func runJetStream(t *testing.T) string {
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
	return s.ClientURL()
}

func TestSubscribeResultsReceivesWorkerPublish(t *testing.T) {
	url := runJetStream(t)
	o, err := NewNatsOrchestrator(url)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()

	// Core NATS, no JetStream ack.
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	publish := func(scanID string, data []byte) {
		t.Helper()
		msg := nats.NewMsg(ResultSubject)
		msg.Header.Set(ScanHeader, scanID)
		msg.Data = data
		if err := nc.PublishMsg(msg); err != nil {
			t.Fatal(err)
		}
		if err := nc.Flush(); err != nil {
			t.Fatal(err)
		}
	}

	// js.Publish waits until the stream has stored it, so it is older than the consumer.
	stale := nats.NewMsg(ResultSubject)
	stale.Header.Set(ScanHeader, o.scanID)
	stale.Data, _ = json.Marshal(types.SimilarityResult{RecordA: "OLD1", RecordB: "OLD2"})
	if _, err := o.js.PublishMsg(stale); err != nil {
		t.Fatal(err)
	}

	got := make(chan types.SimilarityResult, 10)
	if err := o.SubscribeResults(func(res types.SimilarityResult) { got <- res }); err != nil {
		t.Fatal(err)
	}

	want := types.SimilarityResult{RecordA: "REC017", RecordB: "REC018", Score: 0.94, Algorithm: "Levenshtein", IsDuplicate: true}
	data, _ := json.Marshal(want)
	foreign, _ := json.Marshal(types.SimilarityResult{RecordA: "OTHER1", RecordB: "OTHER2"})
	if err := nc.Publish(ResultSubject, foreign); err != nil { // a worker that sends no scan ID
		t.Fatal(err)
	}
	publish("another scan", foreign)
	publish(o.scanID, []byte("not json"))
	publish(o.scanID, data)

	select {
	case res := <-got:
		if res != want {
			t.Errorf("got %+v, want %+v (a stale, foreign or malformed message came first)", res, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler never received the worker result")
	}

	// A JetStream consumer that saw all four messages and acked or terminated each one.
	deadline := time.Now().Add(3 * time.Second)
	for {
		var consumers []*nats.ConsumerInfo
		for ci := range o.js.ConsumersInfo(StreamName) {
			consumers = append(consumers, ci)
		}
		if len(consumers) == 1 && consumers[0].Delivered.Consumer == 4 && consumers[0].NumAckPending == 0 {
			break
		}
		if time.Now().After(deadline) {
			for _, ci := range consumers {
				t.Logf("consumer %s: delivered %d, ack pending %d", ci.Name, ci.Delivered.Consumer, ci.NumAckPending)
			}
			t.Fatalf("want one consumer with 4 delivered and none pending, got %d consumers", len(consumers))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestPublishJobsSendsEachPairOnce(t *testing.T) {
	for _, tc := range []struct {
		name              string
		records, textSize int
		jobs              uint64
	}{
		{"no records", 0, 10, 0},
		{"one record", 1, 10, 0},
		{"one block", 3, 10, 1},
		{"full block", 100, 10, 1},
		{"several blocks", 250, 10, 6},
		{"long texts", 12, 200_000, 21},
		{"escaped texts", 12, -40_000, 21},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := NewNatsOrchestrator(runJetStream(t))
			if err != nil {
				t.Fatal(err)
			}
			defer o.Close()

			text := strings.Repeat("x", max(tc.textSize, 0)) + strings.Repeat("<", max(-tc.textSize, 0))
			records := make([]types.Record, tc.records)
			for i := range records {
				records[i] = types.Record{ID: fmt.Sprint(i), Attributes: map[string]string{"name": text}}
			}
			if err := o.PublishJobs(records); err != nil {
				t.Fatal(err)
			}

			jobs := countMessages(t, o.js, JobSubject)
			if jobs != tc.jobs {
				t.Errorf("sent %d jobs, want %d", jobs, tc.jobs)
			}
			sub, err := o.js.PullSubscribe(JobSubject, "test")
			if err != nil {
				t.Fatal(err)
			}
			seen := map[[2]string]int{}
			for range jobs {
				msgs, err := sub.Fetch(1)
				if err != nil {
					t.Fatal(err)
				}
				var job Job
				if err := json.Unmarshal(msgs[0].Data, &job); err != nil {
					t.Fatal(err)
				}
				for i, a := range job.RecordsA {
					others := job.RecordsB
					if len(others) == 0 {
						others = job.RecordsA[i+1:]
					}
					for _, b := range others {
						seen[[2]string{a.ID, b.ID}]++
					}
				}
				msgs[0].Ack()
			}
			for i := range records {
				for j := i + 1; j < len(records); j++ {
					if n := seen[[2]string{records[i].ID, records[j].ID}]; n != 1 {
						t.Errorf("pair %d, %d was sent %d times, want 1", i, j, n)
					}
				}
			}
			if want := len(records) * (len(records) - 1) / 2; len(seen) != want {
				t.Errorf("sent %d different pairs, want %d", len(seen), want)
			}
		})
	}
}

func TestPublishJobsSendsNothingIfARecordIsTooBig(t *testing.T) {
	o, err := NewNatsOrchestrator(runJetStream(t))
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()

	if err := o.PublishJobs([]types.Record{{ID: "A"}, {ID: "OK"}, {ID: "HUGE", Attributes: map[string]string{"name": strings.Repeat("x", 600_000)}}}); err == nil {
		t.Error("expected an error for a record that fits in no job, got nil")
	}
	if n := countMessages(t, o.js, JobSubject); n != 0 {
		t.Errorf("%d jobs were sent before the error, want 0", n)
	}
}

func TestNatsOrchestratorNilAndDoubleClose(t *testing.T) {
	var nilOrch *NatsOrchestrator
	nilOrch.Close()

	url := runJetStream(t)
	o, err := NewNatsOrchestrator(url)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.SubscribeResults(func(types.SimilarityResult) {}); err != nil {
		t.Fatal(err)
	}

	// Verify the ephemeral consumer exists before Close and is removed by Close.
	obsConn, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer obsConn.Close()
	obsJS, err := obsConn.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	countConsumers := func() int {
		n := 0
		for range obsJS.ConsumersInfo(StreamName) {
			n++
		}
		return n
	}
	if got := countConsumers(); got != 1 {
		t.Fatalf("consumers before Close = %d, want 1", got)
	}

	o.Close()
	o.Close()

	if got := countConsumers(); got != 0 {
		t.Fatalf("consumers after Close = %d, want 0", got)
	}
}

func TestNewNatsOrchestratorJetStreamChecks(t *testing.T) {
	// Server with JetStream disabled should fail initialization.
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: false})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server did not start")
	}
	t.Cleanup(s.Shutdown)

	if _, err := NewNatsOrchestrator(s.ClientURL()); err == nil {
		t.Fatal("expected error when JetStream is disabled, got nil")
	}

	// Pre-existing FARO stream should still allow NewNatsOrchestrator to succeed.
	jsURL := runJetStream(t)
	first, err := NewNatsOrchestrator(jsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	second, err := NewNatsOrchestrator(jsURL)
	if err != nil {
		t.Fatalf("NewNatsOrchestrator with existing stream failed: %v", err)
	}
	second.Close()
}

func TestNewNatsOrchestratorExistingSubjects(t *testing.T) {
	for _, tc := range []struct {
		stream  string
		subject string
		wantErr bool
	}{
		{StreamName, JobSubject, false},
		{StreamName, ResultSubject, false},
		{StreamName, "faro.*", false},
		{JobStreamName, JobSubject, false},
		{"OTHER", JobSubject, true},
		{"OTHER", ResultSubject, true},
	} {
		t.Run(tc.stream+" "+tc.subject, func(t *testing.T) {
			url := runJetStream(t)
			nc, err := nats.Connect(url)
			if err != nil {
				t.Fatal(err)
			}
			defer nc.Close()
			js, err := nc.JetStream()
			if err != nil {
				t.Fatal(err)
			}
			_, err = js.AddStream(&nats.StreamConfig{Name: tc.stream, Subjects: []string{tc.subject}})
			if err != nil {
				t.Fatal(err)
			}

			o, err := NewNatsOrchestrator(url)
			if o != nil {
				defer o.Close()
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("NewNatsOrchestrator error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

// countMessages returns how many messages for subject are stored, across all streams.
func countMessages(t *testing.T, js nats.JetStreamContext, subject string) uint64 {
	t.Helper()
	var n uint64
	for name := range js.StreamNames() {
		info, err := js.StreamInfo(name, &nats.StreamInfoRequest{SubjectsFilter: subject})
		if err != nil {
			t.Fatal(err)
		}
		n += info.State.Subjects[subject]
	}
	return n
}

func TestNewNatsOrchestratorUpgradesOldStream(t *testing.T) {
	url := runJetStream(t)
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}

	// Older versions kept jobs and results in one stream.
	old := &nats.StreamConfig{Name: StreamName, Subjects: []string{JobSubject, ResultSubject}}
	if _, err := js.AddStream(old); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{JobSubject, JobSubject, ResultSubject} {
		if _, err := js.Publish(subject, []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}

	// The second start must leave the queued job alone.
	for i := 0; i < 2; i++ {
		o, err := NewNatsOrchestrator(url)
		if err != nil {
			t.Fatal(err)
		}
		defer o.Close()
		if i == 0 {
			if n := countMessages(t, js, JobSubject); n != 0 {
				t.Errorf("%d old jobs left after the upgrade, want 0", n)
			}
			if err := o.PublishJobs([]types.Record{{ID: "A"}, {ID: "B"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := countMessages(t, js, JobSubject); n != 1 {
		t.Errorf("%d new jobs stored, want 1", n)
	}
	if n := countMessages(t, js, ResultSubject); n != 1 {
		t.Errorf("%d results stored, want the old one kept", n)
	}
}

func TestNewNatsOrchestratorKeepsCustomResultStream(t *testing.T) {
	url := runJetStream(t)
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	_, err = js.AddStream(&nats.StreamConfig{Name: StreamName, Subjects: []string{ResultSubject, "faro.audit"}, MaxMsgs: 100})
	if err != nil {
		t.Fatal(err)
	}

	o, err := NewNatsOrchestrator(url)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	info, err := js.StreamInfo(StreamName)
	if err != nil {
		t.Fatal(err)
	}
	if c := info.Config; len(c.Subjects) != 2 || c.MaxMsgs != 100 {
		t.Errorf("stream now has subjects %v and MaxMsgs %d, want it unchanged", c.Subjects, c.MaxMsgs)
	}
}

func TestNatsOrchestratorNilAndClosedGuards(t *testing.T) {
	var nilOrch *NatsOrchestrator
	if err := nilOrch.PublishJobs([]types.Record{{ID: "A"}, {ID: "B"}}); err == nil {
		t.Fatal("expected error from nil PublishJobs, got nil")
	}
	if err := nilOrch.SubscribeResults(func(types.SimilarityResult) {}); err == nil {
		t.Fatal("expected error from nil SubscribeResults, got nil")
	}

	url := runJetStream(t)
	o, err := NewNatsOrchestrator(url)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()

	if err := o.SubscribeResults(nil); err == nil {
		t.Fatal("expected error from SubscribeResults(nil), got nil")
	}

	o.Close()
	if err := o.SubscribeResults(func(types.SimilarityResult) {}); err == nil {
		t.Fatal("expected error from SubscribeResults after Close, got nil")
	}
	if err := o.PublishJobs([]types.Record{{ID: "A"}, {ID: "B"}}); err == nil {
		t.Fatal("expected error from PublishJobs after Close, got nil")
	}
}
