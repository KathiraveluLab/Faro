package detect

import (
	"encoding/json"
	"faro/internal/pkg/types"
	"fmt"
	"sync"

	"github.com/nats-io/nats.go"
)

const (
	StreamName    = "FARO"
	JobSubject    = "faro.jobs"
	ResultSubject = "faro.results"
)

// NatsOrchestrator manages distributed jobs using NATS JetStream.
type NatsOrchestrator struct {
	nc     *nats.Conn
	js     nats.JetStreamContext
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
		// An existing stream may use a wildcard that covers both subjects.
		for _, subject := range []string{JobSubject, ResultSubject} {
			name, lookupErr := js.StreamNameBySubject(subject)
			if lookupErr != nil || name != StreamName {
				nc.Close()
				return nil, fmt.Errorf("ensure stream %s for %s: %w", StreamName, subject, err)
			}
		}
	}

	return &NatsOrchestrator{nc: nc, js: js}, nil
}

// EnsureStream creates the FARO stream that the master and the worker share.
func EnsureStream(js nats.JetStreamContext) error {
	_, err := js.AddStream(&nats.StreamConfig{
		Name:     StreamName,
		Subjects: []string{JobSubject, ResultSubject},
	})
	return err
}

// PublishJobs pushes record pairs into the JetStream for workers to process.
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

	for i := 0; i < len(records); i++ {
		for j := i + 1; j < len(records); j++ {
			job := Job{RecordA: records[i], RecordB: records[j]}
			data, err := json.Marshal(job)
			if err != nil {
				return err
			}
			_, err = o.js.Publish(JobSubject, data)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// SubscribeResults calls handle for each result workers publish from now on, until Close.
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
