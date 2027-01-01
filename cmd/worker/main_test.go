package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"faro/internal/pkg/detect"
	"faro/internal/pkg/types"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

// freePort returns a TCP port that nothing is listening on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// startNATS runs a JetStream server on port that keeps its data in storeDir.
func startNATS(t *testing.T, port int, storeDir string) *server.Server {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: port, JetStream: true, StoreDir: storeDir})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server did not start")
	}
	t.Cleanup(s.Shutdown)
	return s
}

// startWorker calls run in the background. The returned channel gets run's error
// and is then closed. The worker is stopped when the test ends.
func startWorker(t *testing.T, url string, opts ...nats.Option) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- run(ctx, url, opts...)
		close(errc)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-errc:
		case <-time.After(15 * time.Second):
			t.Error("worker did not stop after cancel")
		}
	})
	return errc
}

// expectDuplicate publishes a pair of matching records as jobs, the way the master does,
// and waits for the worker to report them as a duplicate.
func expectDuplicate(t *testing.T, url, idA, idB string) {
	t.Helper()
	o, err := detect.NewNatsOrchestrator(url)
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()

	got := make(chan types.SimilarityResult, 10)
	if err := o.SubscribeResults(func(res types.SimilarityResult) { got <- res }); err != nil {
		t.Fatal(err)
	}
	records := []types.Record{
		{ID: idA, Attributes: map[string]string{"patient": "Jane Smith", "name": "ASA 81mg"}},
		{ID: idB, Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81 mg"}},
	}
	if err := o.PublishJobs(records); err != nil {
		t.Fatal(err)
	}

	select {
	case res := <-got:
		if res.RecordA != idA || res.RecordB != idB || !res.IsDuplicate {
			t.Fatalf("got result %+v, want %s <-> %s as duplicate", res, idA, idB)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("worker never reported %s <-> %s", idA, idB)
	}
}

func TestRunProcessesJobs(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	errc := startWorker(t, s.ClientURL())

	expectDuplicate(t, s.ClientURL(), "REC001", "REC002")

	select {
	case err := <-errc:
		t.Fatalf("run returned early: %v", err)
	default:
	}
}

func TestRunKeepsScansApart(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	scan := func(id string) (*detect.NatsOrchestrator, <-chan types.SimilarityResult) {
		t.Helper()
		o, err := detect.NewNatsOrchestrator(s.ClientURL())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(o.Close)
		got := make(chan types.SimilarityResult, 10)
		if err := o.SubscribeResults(func(res types.SimilarityResult) { got <- res }); err != nil {
			t.Fatal(err)
		}
		if err := o.PublishJobs([]types.Record{
			{ID: id + "1", Attributes: map[string]string{"patient": "Jane Smith", "name": "ASA 81mg"}},
			{ID: id + "2", Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81 mg"}},
		}); err != nil {
			t.Fatal(err)
		}
		return o, got
	}

	// Scan A stops before a worker does its job. Scans B and C run at the same time.
	stopped, _ := scan("A")
	stopped.Close()
	_, gotB := scan("B")
	_, gotC := scan("C")
	startWorker(t, s.ClientURL())

	// One worker does the jobs in order, so results of other scans would arrive first.
	for id, got := range map[string]<-chan types.SimilarityResult{"B": gotB, "C": gotC} {
		select {
		case res := <-got:
			if res.RecordA != id+"1" || res.RecordB != id+"2" {
				t.Errorf("scan %s got %s <-> %s from another scan", id, res.RecordA, res.RecordB)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("scan %s never got its result", id)
		}
	}
}

func TestRunMarksMatchWithNoPatient(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	o, err := detect.NewNatsOrchestrator(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	got := make(chan types.SimilarityResult, 10)
	if err := o.SubscribeResults(func(res types.SimilarityResult) { got <- res }); err != nil {
		t.Fatal(err)
	}
	if err := o.PublishJobs([]types.Record{
		{ID: "REC001", Attributes: map[string]string{"patient": "Jane Smith", "name": "ASA 81mg"}},
		{ID: "REC002", Attributes: map[string]string{"name": "Aspirin 81 mg"}},
	}); err != nil {
		t.Fatal(err)
	}
	startWorker(t, s.ClientURL())

	select {
	case res := <-got:
		if res.IsDuplicate || !res.PatientUnknown {
			t.Fatalf("got result %+v, want PatientUnknown and no duplicate", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker never reported the match")
	}
}

func TestRunRemovesFinishedJobs(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	startWorker(t, s.ClientURL())
	expectDuplicate(t, s.ClientURL(), "REC001", "REC002")

	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	// The worker rejects a job it cannot read, and that one must not stay either.
	if _, err := js.Publish(detect.JobSubject, []byte("not json")); err != nil {
		t.Fatal(err)
	}

	stream, err := js.StreamNameBySubject(detect.JobSubject)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := js.StreamInfo(stream, &nats.StreamInfoRequest{SubjectsFilter: detect.JobSubject})
		if err != nil {
			t.Fatal(err)
		}
		n := info.State.Subjects[detect.JobSubject]
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d finished jobs still stored, want 0", n)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunRetriesRejectedResult(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	// One result fills the stream, so it rejects the worker's result.
	cfg := &nats.StreamConfig{
		Name:     detect.StreamName,
		Subjects: []string{detect.ResultSubject},
		MaxMsgs:  1,
		Discard:  nats.DiscardNew,
	}
	if _, err := js.AddStream(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := js.Publish(detect.ResultSubject, []byte("{}")); err != nil {
		t.Fatal(err)
	}

	o, err := detect.NewNatsOrchestrator(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	got := make(chan types.SimilarityResult, 10)
	if err := o.SubscribeResults(func(res types.SimilarityResult) { got <- res }); err != nil {
		t.Fatal(err)
	}
	if err := o.PublishJobs([]types.Record{
		{ID: "REC001", Attributes: map[string]string{"patient": "Jane Smith", "name": "ASA 81mg"}},
		{ID: "REC002", Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81 mg"}},
	}); err != nil {
		t.Fatal(err)
	}
	startWorker(t, s.ClientURL())

	// The first try is over once the job is acked or delivered again.
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := js.ConsumerInfo(detect.JobStreamName, "faro-worker")
		if err == nil && (info.AckFloor.Consumer >= 1 || info.Delivered.Consumer >= 2) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker never tried the job: info %+v, err %v", info, err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cfg.MaxMsgs = -1
	if _, err := js.UpdateStream(cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-got:
		if res.RecordA != "REC001" || res.RecordB != "REC002" || !res.IsDuplicate {
			t.Fatalf("got result %+v, want REC001 <-> REC002 as duplicate", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("result was lost after the stream rejected it")
	}
}

func TestRunReachesJobsBehindFailingOnes(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	startWorker(t, s.ClientURL())
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, err := js.ConsumerInfo(detect.JobStreamName, "faro-worker")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker never subscribed: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// No stream stores results, so every matching job keeps failing.
	if err := js.DeleteStream(detect.StreamName); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Aspirin 81mg", "Aspirin 81mg", "Aspirin 81mg", "Aspirin 81mg", "Aspirin 81mg", "Lisinopril 10mg"} {
		data, err := json.Marshal(detect.Job{
			RecordsA: []types.Record{{ID: "REC001", Attributes: map[string]string{"name": "Aspirin 81mg"}}},
			RecordsB: []types.Record{{ID: "REC002", Attributes: map[string]string{"name": name}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := js.Publish(detect.JobSubject, data); err != nil {
			t.Fatal(err)
		}
	}

	for {
		info, err := js.ConsumerInfo(detect.JobStreamName, "faro-worker")
		if err == nil && info.NumPending == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker never reached the last job: info %+v, err %v", info, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- run(ctx, s.ClientURL()) }()

	expectDuplicate(t, s.ClientURL(), "REC001", "REC002")
	cancel()

	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("run returned %v after cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancel")
	}
}

// natsURL is the client URL for a server on port.
func natsURL(port int) string {
	return fmt.Sprintf("nats://127.0.0.1:%d", port)
}

func TestRunWaitsForNATSAtStartup(t *testing.T) {
	port := freePort(t)
	errc := startWorker(t, natsURL(port))

	// Nothing is listening yet: the worker must keep waiting, not exit.
	select {
	case err := <-errc:
		t.Fatalf("run returned before NATS started: %v", err)
	case <-time.After(time.Second):
	}

	startNATS(t, port, t.TempDir())
	expectDuplicate(t, natsURL(port), "REC001", "REC002")
}

func TestRunReturnsWhenConnectionCloses(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	// No reconnects, so stopping the server closes the connection for good.
	errc := startWorker(t, s.ClientURL(), nats.MaxReconnects(0))
	expectDuplicate(t, s.ClientURL(), "REC001", "REC002")

	s.Shutdown()

	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("run returned nil after the connection closed, want an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run kept looping after the connection closed")
	}
}

func TestRunResumesAfterNATSRestart(t *testing.T) {
	port, storeDir := freePort(t), t.TempDir()
	s := startNATS(t, port, storeDir)
	errc := startWorker(t, natsURL(port), nats.ReconnectWait(100*time.Millisecond))
	expectDuplicate(t, natsURL(port), "REC001", "REC002")

	s.Shutdown()
	time.Sleep(time.Second)
	startNATS(t, port, storeDir)

	expectDuplicate(t, natsURL(port), "REC003", "REC004")
	select {
	case err := <-errc:
		t.Fatalf("run returned during the outage: %v", err)
	default:
	}
}

func TestRunRecoversWhenNATSLosesItsData(t *testing.T) {
	port := freePort(t)
	s := startNATS(t, port, t.TempDir())
	errc := startWorker(t, natsURL(port), nats.ReconnectWait(100*time.Millisecond))
	expectDuplicate(t, natsURL(port), "REC001", "REC002")

	s.Shutdown()
	time.Sleep(time.Second)
	startNATS(t, port, t.TempDir())

	expectDuplicate(t, natsURL(port), "REC003", "REC004")
	select {
	case err := <-errc:
		t.Fatalf("run returned after the data loss: %v", err)
	default:
	}
}

func TestRunFindsSameDuplicatesAsLocalRun(t *testing.T) {
	names := []string{"ASA 81mg", "Aspirin 81 mg", "Warfarin 5mg", "Warfarin 5 mg tablet", "HCTZ 25 milligram", "Hydrochlorothiazide 25mg", "Metformin 500mg"}
	records := make([]types.Record, 250)
	for i := range records {
		records[i] = types.Record{ID: fmt.Sprintf("REC%03d", i), Attributes: map[string]string{"patient": fmt.Sprint("Patient ", i%60), "name": names[i%len(names)]}}
	}
	delete(records[7].Attributes, "patient")
	want := detect.NewOrchestrator(detect.Levenshtein{}, detect.NewClinicalNormalizer(), 4).Run(records)

	s := startNATS(t, -1, t.TempDir())
	for range 3 {
		startWorker(t, s.ClientURL())
	}
	o, err := detect.NewNatsOrchestrator(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	results := make(chan types.SimilarityResult, 1000)
	if err := o.SubscribeResults(func(res types.SimilarityResult) { results <- res }); err != nil {
		t.Fatal(err)
	}
	if err := o.PublishJobs(records); err != nil {
		t.Fatal(err)
	}

	if len(want) == 0 {
		t.Fatal("no duplicates to compare")
	}
	got := map[types.SimilarityResult]int{}
	for i := range want {
		select {
		case res := <-results:
			got[res]++
		case <-time.After(10 * time.Second):
			t.Fatalf("workers reported %d results, local run found %d", i, len(want))
		}
	}
	for _, res := range want {
		if got[res] != 1 {
			t.Errorf("workers reported %+v %d times, want 1", res, got[res])
		}
	}
	select {
	case res := <-results:
		t.Errorf("extra result %+v", res)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRunRepeatsNoResultOnRetry(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	cfg := &nats.StreamConfig{
		Name:     detect.StreamName,
		Subjects: []string{detect.ResultSubject},
		MaxMsgs:  1,
		Discard:  nats.DiscardNew,
	}
	if _, err := js.AddStream(cfg); err != nil {
		t.Fatal(err)
	}
	o, err := detect.NewNatsOrchestrator(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	got := make(chan types.SimilarityResult, 10)
	if err := o.SubscribeResults(func(res types.SimilarityResult) { got <- res }); err != nil {
		t.Fatal(err)
	}
	if err := o.PublishJobs([]types.Record{
		{ID: "A", Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81mg"}},
		{ID: "B", Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81mg"}},
		{ID: "C", Attributes: map[string]string{"patient": "Jane Smith", "name": "Aspirin 81mg"}},
	}); err != nil {
		t.Fatal(err)
	}
	startWorker(t, s.ClientURL())

	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := js.ConsumerInfo(detect.JobStreamName, "faro-worker")
		if err == nil && info.Delivered.Consumer >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker never retried the job: info %+v, err %v", info, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cfg.MaxMsgs = -1
	if _, err := js.UpdateStream(cfg); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"A-B", "A-C", "B-C"} {
		select {
		case res := <-got:
			if pair := res.RecordA + "-" + res.RecordB; pair != want {
				t.Fatalf("got result %s, want %s", pair, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("never got result %s", want)
		}
	}
	select {
	case res := <-got:
		t.Errorf("extra result %+v", res)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRunKeepsJobWithSlowRow(t *testing.T) {
	s := startNATS(t, -1, t.TempDir())
	o, err := detect.NewNatsOrchestrator(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	const ackWait = time.Second
	if _, err := js.AddConsumer(detect.JobStreamName, &nats.ConsumerConfig{Durable: "faro-worker", AckPolicy: nats.AckExplicitPolicy, AckWait: ackWait}); err != nil {
		t.Fatal(err)
	}
	records := make([]types.Record, 101)
	for i := range records {
		records[i] = types.Record{ID: fmt.Sprint(i), Attributes: map[string]string{"name": strings.Repeat(string(rune('a'+i%26)), 2500)}}
	}
	data, err := json.Marshal(detect.Job{RecordsA: records[:1], RecordsB: records[1:]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.Publish(detect.JobSubject, data); err != nil {
		t.Fatal(err)
	}
	startWorker(t, s.ClientURL())
	startWorker(t, s.ClientURL())

	deadline := time.Now().Add(60 * time.Second)
	for {
		info, err := js.ConsumerInfo(detect.JobStreamName, "faro-worker")
		if err != nil {
			t.Fatal(err)
		}
		if info.Delivered.Consumer > 1 {
			t.Fatal("job was delivered again while the worker was still busy with it")
		}
		if info.AckFloor.Consumer == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
