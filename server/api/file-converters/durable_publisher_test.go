package fileconverters

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestDurableDocumentPublisherDisconnectedReadiness(t *testing.T) {
	var missing *NATSSubscriber
	if missing.Connected() || (&NATSSubscriber{}).Connected() {
		t.Fatal("uninitialized publisher reported connected")
	}
}

// NATS_TEST_URL must point to an isolated JetStream server. This test creates
// and removes a uniquely named stream; it never uses an application stream.
func TestDurableDocumentPublisherStableID(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("NATS_TEST_URL"))
	if endpoint == "" {
		t.Skip("set NATS_TEST_URL to an isolated JetStream server")
	}
	publisher, err := NewNATSSubscriber(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer publisher.Close()
	if !publisher.Connected() {
		t.Fatal("new publisher did not connect")
	}
	js, err := publisher.conn.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	suffix := strings.ReplaceAll(nats.NewInbox(), ".", "-")
	stream, subject := "publisher-test-"+suffix, "publisher.test."+suffix
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := publisher.RequireDurableSubject(ctx, subject); err == nil {
		t.Fatal("accepted a subject without an existing stream")
	}
	if _, err = js.AddStream(&nats.StreamConfig{Name: stream, Subjects: []string{subject}, Storage: nats.FileStorage, Duplicates: time.Minute}); err != nil {
		t.Fatal(err)
	}
	defer js.DeleteStream(stream)
	if err = publisher.RequireDurableSubject(ctx, subject); err != nil {
		t.Fatal(err)
	}
	info, err := js.StreamInfo(stream)
	if err != nil || info.State.Msgs != 0 {
		t.Fatalf("validation changed stream messages: info=%+v err=%v", info, err)
	}
	const messageID = "outbox-test-1"
	const original = `{"record_id":42,"user_id":"test-user"}`
	if err = publisher.PublishDurableWithID(ctx, subject, []byte(original), messageID); err != nil {
		t.Fatal(err)
	}
	// The same persisted outbox identity is retried after a hypothetical lost
	// acknowledgement. A different payload demonstrates which message survived.
	if err = publisher.PublishDurableWithID(ctx, subject, []byte(`{"record_id":99}`), messageID); err != nil {
		t.Fatal(err)
	}
	info, err = js.StreamInfo(stream)
	if err != nil || info.State.Msgs != 1 {
		t.Fatalf("stable ID was not deduplicated: info=%+v err=%v", info, err)
	}
	stored, err := js.GetMsg(stream, info.State.FirstSeq)
	if err != nil || string(stored.Data) != original {
		t.Fatalf("original persisted payload changed: message=%+v err=%v", stored, err)
	}
	// Delete the test stream before closing its owned connection; the deferred
	// cleanup is also retained for early failures above.
	if err = js.DeleteStream(stream); err != nil {
		t.Fatal(err)
	}
	publisher.Close()
	if publisher.Connected() {
		t.Fatal("closed publisher still reports connected")
	}
	if err = publisher.PublishDurableWithID(ctx, subject, []byte(original), "outbox-test-2"); err == nil {
		t.Fatal("closed publisher accepted a delivery")
	}
}
