package fileconverters

import (
	"context"
	"database/sql"
	"github.com/chendingplano/deepdoc/server/api/pausedwork"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
	_ "github.com/lib/pq"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

type cancellationTestLogger struct {
	ApiTypes.JimoLogger
	errors chan string
	infos  chan string
}

func (l *cancellationTestLogger) Error(message string, _ ...any) { l.errors <- message }
func (l *cancellationTestLogger) Info(message string, _ ...any) {
	if strings.Contains(message, "paused delivery") {
		l.infos <- message
	}
}

func TestPausedDeliveryCancellationRemainsAvailableWithoutAlert(t *testing.T) {
	url := os.Getenv("NATS_TEST_URL")
	if url == "" {
		t.Skip("set NATS_TEST_URL to an isolated JetStream server")
	}
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	suffix := strings.ReplaceAll(nats.NewInbox(), ".", "-")
	stream, subject, durable := "cancel-test-"+suffix, "cancel.test."+suffix, "worker"
	if _, err := js.AddStream(&nats.StreamConfig{Name: stream, Subjects: []string{subject}}); err != nil {
		t.Fatal(err)
	}
	defer js.DeleteStream(stream)
	logger := &cancellationTestLogger{JimoLogger: loggerutil.CreateDefaultLogger("20261129-101"), errors: make(chan string, 4), infos: make(chan string, 4)}
	sub := &NATSSubscriber{conn: nc, logger: logger}
	started := make(chan struct{}, 1)
	sub.DeferDelivery = func(ctx context.Context, _ *nats.Msg) (bool, error) {
		started <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exited := make(chan error, 1)
	go func() {
		exited <- sub.SubscribeConcurrent(ctx, subject, durable, 1, func(context.Context, []byte) error { return nil })
	}()
	waitForConsumer(t, js, stream, durable, func(i *nats.ConsumerInfo) bool { return i.PushBound })
	if _, err := js.Publish(subject, []byte("sample")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not start")
	}
	cancel()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscription did not stop")
	}
	select {
	case message := <-logger.errors:
		t.Fatalf("cancellation raised error: %s", message)
	case <-logger.infos:
	case <-time.After(5 * time.Second):
		t.Fatal("no cancellation log")
	}
	info, err := js.ConsumerInfo(stream, durable)
	if err != nil || uint64(info.NumAckPending)+info.NumPending != 1 {
		t.Fatalf("message no longer pending: info=%+v err=%v", info, err)
	}
}

// Run against an isolated JetStream server, never a production stream:
// NATS_TEST_URL=nats://127.0.0.1:14222 go test -run TestJetStreamDurableDelivery .
func TestJetStreamDurableDelivery(t *testing.T) {
	url := os.Getenv("NATS_TEST_URL")
	if url == "" {
		t.Skip("set NATS_TEST_URL to an isolated JetStream server")
	}
	t.Setenv("DOC_PROCESSOR_ACK_WAIT_SEC", "1")
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	suffix := strings.ReplaceAll(nats.NewInbox(), ".", "-")
	stream := "health-test-" + suffix
	subject := "health-test." + suffix
	durable := "worker"
	if _, err := js.AddStream(&nats.StreamConfig{Name: stream, Subjects: []string{subject}}); err != nil {
		t.Fatal(err)
	}
	defer js.DeleteStream(stream)
	subscriber := &NATSSubscriber{conn: nc}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	exited := make(chan error, 1)
	var deliveries atomic.Int64
	go func() {
		exited <- subscriber.SubscribeConcurrent(ctx, subject, durable, 2, func(ctx context.Context, _ []byte) error {
			deliveries.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	waitForConsumer(t, js, stream, durable, func(i *nats.ConsumerInfo) bool { return i.PushBound })
	if _, err := js.Publish(subject, []byte(`{"record_id":400}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	waitForConsumer(t, js, stream, durable, func(i *nats.ConsumerInfo) bool { return i.NumAckPending == 1 })
	// Exceed the configured ACK deadline. InProgress must prevent redelivery.
	time.Sleep(1500 * time.Millisecond)
	info, err := js.ConsumerInfo(stream, durable)
	if err != nil {
		t.Fatal(err)
	}
	if info.NumAckPending != 1 || info.NumRedelivered != 0 || deliveries.Load() != 1 {
		t.Fatalf("premature ACK or duplicate delivery: info=%+v deliveries=%d", info, deliveries.Load())
	}
	close(release)
	waitForConsumer(t, js, stream, durable, func(i *nats.ConsumerInfo) bool { return i.NumAckPending == 0 })
	cancel()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscription did not stop")
	}
	waitForConsumer(t, js, stream, durable, func(i *nats.ConsumerInfo) bool { return !i.PushBound })
	// This event is published while the process is stopped. Its durable must
	// still exist, and a restarted subscription must receive it.
	if _, err := js.Publish(subject, []byte(`{"record_id":401}`)); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	received := make(chan struct{}, 1)
	exited2 := make(chan error, 1)
	go func() {
		exited2 <- subscriber.Subscribe(ctx2, subject, durable, func(context.Context, []byte) error { received <- struct{}{}; return nil })
	}()
	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("durable lost event during restart")
	}
	cancel2()
	select {
	case err := <-exited2:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second subscription did not stop")
	}
}

func waitForConsumer(t *testing.T, js nats.JetStreamContext, stream, durable string, condition func(*nats.ConsumerInfo) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		info, err := js.ConsumerInfo(stream, durable)
		if err == nil && condition(info) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	info, err := js.ConsumerInfo(stream, durable)
	t.Fatalf("consumer did not reach expected state: info=%+v err=%v", info, err)
}

// This test uses a disposable database and an isolated JetStream server.
func TestPausedDeliveryWaitingForSlot(t *testing.T) {
	if os.Getenv("PAUSED_WORK_TEST_DB") != "1" || os.Getenv("NATS_TEST_URL") == "" {
		t.Skip("requires disposable PostgreSQL and JetStream")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lock, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err = lock.ExecContext(ctx, `SELECT pg_advisory_lock(2026112504)`); err != nil {
		t.Fatal(err)
	}
	defer lock.ExecContext(context.Background(), `SELECT pg_advisory_unlock(2026112504)`)
	if _, err = db.Exec(`DELETE FROM kb.paused_work_requests WHERE service='doc-processor'`); err != nil {
		t.Fatal(err)
	}
	if err = pausedwork.SetPaused(ctx, db, "doc-processor", false); err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(os.Getenv("NATS_TEST_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	stream := "pause-test-" + strings.ReplaceAll(nats.NewInbox(), ".", "-")
	subject := "pause.test." + stream
	if _, err = js.AddStream(&nats.StreamConfig{Name: stream, Subjects: []string{subject}}); err != nil {
		t.Fatal(err)
	}
	defer js.DeleteStream(stream)
	sub := &NATSSubscriber{conn: nc, logger: loggerutil.CreateDefaultLogger("20261125-632")}
	sub.DeferDelivery = func(ctx context.Context, msg *nats.Msg) (bool, error) {
		meta, err := msg.Metadata()
		if err != nil {
			return false, err
		}
		return pausedwork.SaveIfPaused(ctx, db, "doc-processor", meta.Stream, meta.Sequence.Stream, msg.Subject, msg.Data)
	}
	started := make(chan string, 2)
	release := make(chan struct{})
	exited := make(chan error, 1)
	go func() {
		exited <- sub.SubscribeConcurrent(ctx, subject, "worker", 1, func(_ context.Context, payload []byte) error {
			started <- string(payload)
			if string(payload) == "first" {
				<-release
			}
			return nil
		})
	}()
	waitForConsumer(t, js, stream, "worker", func(i *nats.ConsumerInfo) bool { return i.PushBound })
	if _, err = js.Publish(subject, []byte("first")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first did not start")
	}
	if _, err = js.Publish(subject, []byte("second")); err != nil {
		t.Fatal(err)
	}
	waitForConsumer(t, js, stream, "worker", func(i *nats.ConsumerInfo) bool { return i.NumAckPending == 2 })
	if err = pausedwork.SetPaused(ctx, db, "doc-processor", true); err != nil {
		t.Fatal(err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int
		if err = db.QueryRow(`SELECT count(*) FROM kb.paused_work_requests WHERE service='doc-processor'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiting message was not saved")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case <-started:
		t.Fatal("second started while paused")
	default:
	}
	if err = pausedwork.SetPaused(ctx, db, "doc-processor", false); err != nil {
		t.Fatal(err)
	}
	if ok, err := pausedwork.ReplayOne(ctx, db, "doc-processor", func(s string, p []byte) error { return sub.PublishDurable(ctx, s, p) }); err != nil || !ok {
		t.Fatalf("replay=%v error=%v", ok, err)
	}
	select {
	case got := <-started:
		if got != "second" {
			t.Fatal(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("saved message not resumed")
	}
	cancel()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("subscriber did not stop")
	}
}
