package main

import (
	"context"
	"encoding/json"
	"errors"
	"faro/internal/pkg/detect"
	"fmt"
	"github.com/nats-io/nats.go"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	natsURL := os.Getenv("NATS_URL")
	if natsURL == "" {
		natsURL = nats.DefaultURL
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, natsURL); err != nil {
		fmt.Printf("Error: %v\n", err)
		stop()
		os.Exit(1)
	}
}

// run processes comparison jobs until ctx is cancelled. opts are passed to nats.Connect.
func run(ctx context.Context, natsURL string, opts ...nats.Option) error {
	fmt.Printf("Faro Distributed Worker starting. Connecting to NATS at %s...\n", natsURL)

	// Keep trying to reach NATS, at startup and after an outage, instead of giving up.
	opts = append([]nats.Option{nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1)}, opts...)
	nc, err := nats.Connect(natsURL, opts...)
	if err != nil {
		return err
	}
	defer nc.Close()

	js, err := nc.JetStream()
	if err != nil {
		return err
	}

	sub, ackWait, err := subscribeJobs(ctx, js)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	orchestrator := detect.NewOrchestrator(detect.Levenshtein{}, detect.NewClinicalNormalizer(), 1)

	fmt.Println("Worker ready. Listening for comparison jobs...")

	for {
		select {
		case <-ctx.Done():
			fmt.Println("Shutting down worker...")
			return nil
		default:
			msgs, err := sub.Fetch(1, nats.MaxWait(1*time.Second))
			if err != nil {
				if nc.IsClosed() {
					// Every later Fetch would fail at once, so stop instead of spinning.
					return fmt.Errorf("nats connection closed: %w", err)
				}
				if !errors.Is(err, nats.ErrTimeout) {
					fmt.Printf("Fetch failed: %v\n", err)
					select {
					case <-ctx.Done():
					case <-time.After(retryWait):
					}
				}
				if errors.Is(err, nats.ErrNoResponders) {
					// NATS lost its data, so the stream and the consumer must be created again.
					if newSub, newWait, err := subscribeJobs(ctx, js); err == nil {
						sub, ackWait = newSub, newWait
					}
				}
				continue
			}

		nextJob:
			for _, msg := range msgs {
				var job detect.Job
				if err := json.Unmarshal(msg.Data, &job); err != nil {
					msg.Term()
					continue
				}

				meta, err := msg.Metadata()
				if err != nil {
					msg.Term()
					continue
				}

				stop := keepAlive(msg, ackWait/3)
				for i, result := range orchestrator.RunJob(job) {
					reply := nats.NewMsg(detect.ResultSubject)
					reply.Header.Set(detect.ScanHeader, msg.Header.Get(detect.ScanHeader))
					reply.Data, _ = json.Marshal(result)
					id := fmt.Sprintf("%s-%d-%d", msg.Header.Get(detect.ScanHeader), meta.Sequence.Stream, i)
					if _, err := js.PublishMsg(reply, nats.MsgId(id)); err != nil {
						fmt.Printf("Publishing result failed: %v\n", err)
						stop()
						msg.NakWithDelay(retryDelay(msg))
						continue nextJob
					}
					if result.IsDuplicate {
						fmt.Printf("Duplicate Found: %s <-> %s (%.2f)\n", result.RecordA, result.RecordB, result.Score)
					}
				}

				stop()
				// Acknowledge the message
				msg.Ack()
			}
		}
	}
}

func keepAlive(msg *nats.Msg, interval time.Duration) (stop func()) {
	ticker := time.NewTicker(interval)
	done := make(chan struct{})
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				msg.InProgress()
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}

// retryWait is how long the worker waits before retrying a NATS call that failed.
const retryWait = time.Second

// maxRetryWait caps the wait between tries of a job whose result can't be stored.
const maxRetryWait = 30 * time.Second

// retryDelay doubles the wait on each delivery, so jobs that keep failing don't hold up the rest.
func retryDelay(msg *nats.Msg) time.Duration {
	meta, err := msg.Metadata()
	if err != nil {
		return retryWait
	}
	return min(retryWait<<min(meta.NumDelivered-1, 5), maxRetryWait)
}

// subscribeJobs creates the pull subscriber for comparison jobs, retrying until
// NATS answers, ctx is cancelled or the connection is closed.
func subscribeJobs(ctx context.Context, js nats.JetStreamContext) (*nats.Subscription, time.Duration, error) {
	for {
		// The worker can start before the master has created the stream.
		if err := detect.EnsureStream(js); err != nil {
			fmt.Printf("Stream info: %v\n", err)
		}

		sub, err := js.PullSubscribe(detect.JobSubject, "faro-worker")
		if err == nil {
			var info *nats.ConsumerInfo
			if info, err = sub.ConsumerInfo(); err == nil {
				return sub, info.Config.AckWait, nil
			}
		}
		if errors.Is(err, nats.ErrConnectionClosed) {
			return nil, 0, err
		}
		fmt.Printf("Waiting for NATS: %v\n", err)

		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(retryWait):
		}
	}
}
