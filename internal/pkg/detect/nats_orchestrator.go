package detect

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"faro/internal/pkg/types"
	"fmt"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	StreamName    = "FARO"
	JobStreamName = "FARO_JOBS"
	JobSubject    = "faro.jobs"
	ResultSubject = "faro.results"

	// ScanHeader names the scan a job belongs to. Scans share the subjects above, so the
	// worker copies it to the result and the master skips results of other scans.
	ScanHeader = "Faro-Scan-Id"
)

// NatsOrchestrator manages the distributed jobs of one scan using NATS JetStream.
type NatsOrchestrator struct {
	nc     *nats.Conn
	js     nats.JetStreamContext
	scanID string
	mu     sync.Mutex
	subs   []*nats.Subscription
	closed bool
}

func NewNatsOrchestrator(url string) (*NatsOrchestrator, error) {
	nc, err := nats.Connect(url)
	if err != nil {
		return nil, err
	}

	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, err
	}

	if err := EnsureStream(js); err != nil {
		// An existing stream may have other settings, as long as it covers its subject.
		for subject, stream := range map[string]string{JobSubject: JobStreamName, ResultSubject: StreamName} {
			name, lookupErr := js.StreamNameBySubject(subject)
			if lookupErr != nil || name != stream {
				nc.Close()
				return nil, fmt.Errorf("ensure stream %s for %s: %w", stream, subject, err)
			}
		}
	}

	return &NatsOrchestrator{nc: nc, js: js, scanID: rand.Text()}, nil
}

// EnsureStream creates the two streams that the master and the worker share: FARO for
// results, and a work queue for jobs, which deletes each job once a worker acks it.
func EnsureStream(js nats.JetStreamContext) error {
	_, err := js.AddStream(&nats.StreamConfig{
		Name:     StreamName,
		Subjects: []string{ResultSubject},
	})
	if errors.Is(err, nats.ErrStreamNameAlreadyInUse) {
		err = removeJobsFromResults(js)
	}
	if err != nil {
		return err
	}

	_, err = js.AddStream(&nats.StreamConfig{
		Name:      JobStreamName,
		Subjects:  []string{JobSubject},
		Retention: nats.WorkQueuePolicy,
	})
	return err
}

// removeJobsFromResults updates a FARO stream from an older version, which held jobs as
// well as results. Its old jobs are dropped: the master queues every pair when it starts.
// A FARO stream that doesn't cover jobs is left as it is.
func removeJobsFromResults(js nats.JetStreamContext) error {
	name, err := js.StreamNameBySubject(JobSubject)
	if err != nil && !errors.Is(err, nats.ErrNoMatchingStream) {
		return err
	}
	if name != StreamName {
		return nil
	}
	if err := js.PurgeStream(StreamName, &nats.StreamPurgeRequest{Subject: JobSubject}); err != nil {
		return err
	}
	info, err := js.StreamInfo(StreamName)
	if err != nil {
		return err
	}
	info.Config.Subjects = []string{ResultSubject}
	_, err = js.UpdateStream(&info.Config)
	return err
}

func (o *NatsOrchestrator) HasWorker() bool {
	// A busy worker isn't waiting for jobs, so keep looking for two seconds.
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		info, err := o.js.ConsumerInfo(JobStreamName, "faro-worker")
		if err != nil {
			return false
		}
		if info.NumWaiting > 0 {
			return true
		}
	}
	return false
}

const blockSize = 100

func splitBlocks(records []types.Record, maxBytes int) ([][]types.Record, error) {
	var blocks [][]types.Record
	start, size := 0, 0
	for i, r := range records {
		data, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		n := len(data) + 1
		if n > maxBytes {
			return nil, fmt.Errorf("record %s is too big for a NATS message", r.ID)
		}
		if i-start == blockSize || size+n > maxBytes {
			blocks = append(blocks, records[start:i])
			start, size = i, 0
		}
		size += n
	}
	return append(blocks, records[start:]), nil
}

// PublishJobs sends the records to the workers in blocks, so that every pair is compared once.
func (o *NatsOrchestrator) PublishJobs(records []types.Record) error {
	if o == nil || o.js == nil {
		return fmt.Errorf("nats orchestrator is not initialized")
	}
	o.mu.Lock()
	closed := o.closed
	o.mu.Unlock()
	if closed {
		return fmt.Errorf("nats orchestrator is closed")
	}

	if len(records) < 2 {
		return nil
	}
	blocks, err := splitBlocks(records, int(o.nc.MaxPayload()-1024)/2)
	if err != nil {
		return err
	}
	for i := range blocks {
		for j := i; j < len(blocks); j++ {
			job := Job{RecordsA: blocks[i]}
			if j > i {
				job.RecordsB = blocks[j]
			}
			data, err := json.Marshal(job)
			if err != nil {
				return err
			}
			msg := nats.NewMsg(JobSubject)
			msg.Header.Set(ScanHeader, o.scanID)
			msg.Data = data
			_, err = o.js.PublishMsg(msg)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// SubscribeResults calls handle for each result workers publish for this scan from now on,
// until Close.
func (o *NatsOrchestrator) SubscribeResults(handle func(types.SimilarityResult)) error {
	if o == nil || o.js == nil {
		return fmt.Errorf("nats orchestrator is not initialized")
	}
	if handle == nil {
		return fmt.Errorf("result handler must not be nil")
	}
	o.mu.Lock()
	closed := o.closed
	o.mu.Unlock()
	if closed {
		return fmt.Errorf("nats orchestrator is closed")
	}

	sub, err := o.js.Subscribe(ResultSubject, func(msg *nats.Msg) {
		if msg.Header.Get(ScanHeader) != o.scanID {
			msg.Ack()
			return
		}
		var res types.SimilarityResult
		if err := json.Unmarshal(msg.Data, &res); err != nil {
			fmt.Printf("Skipping bad result message: %v\n", err)
			msg.Term()
			return
		}
		handle(res)
		msg.Ack()
	}, nats.DeliverNew(), nats.ManualAck())
	if err != nil {
		return err
	}

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		_ = sub.Unsubscribe()
		return fmt.Errorf("nats orchestrator is closed")
	}
	o.subs = append(o.subs, sub)
	o.mu.Unlock()
	return nil
}

func (o *NatsOrchestrator) Close() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.closed = true
	subs := o.subs
	o.subs = nil
	o.mu.Unlock()

	for _, sub := range subs {
		_ = sub.Unsubscribe()
	}
	if o.nc != nil {
		o.nc.Close()
	}
}
