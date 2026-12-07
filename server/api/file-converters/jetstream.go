package fileconverters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/nats-io/nats.go"
)

type NATSSubscriber struct {
	conn      *nats.Conn
	logger    ApiTypes.JimoLogger
	subsMu    sync.Mutex
	subs      []*nats.Subscription
	consumers map[*nats.Subscription]consumerRef

	// OnBusyExhausted, when set, is called once a message has been delivered
	// maxBusyTries times and the document's processing lease was still held.
	// The message is then acknowledged (no more retries).
	OnBusyExhausted func(ctx context.Context, payload []byte, tries uint64)
	DeferDelivery   func(context.Context, *nats.Msg) (bool, error)
}

type consumerRef struct{ stream, name string }

var invalidConsumerNameCharsRE = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// maxBusyTries is how many times an event is delivered while its document's
// processing lease is held by another run before it is failed. Redelivery is
// 30s apart, so the default of 20 tolerates a ~10 minute run.
func maxBusyTries() uint64 {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("DOC_PROCESSOR_MAX_LEASE_TRIES")))
	if err != nil || n < 1 {
		return 20
	}
	return uint64(n)
}

func shouldAckOnHandlerError(err error) bool {
	return errors.Is(err, ErrMissingParsedSuccess) ||
		errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrResultFileNotFound) ||
		errors.Is(err, ErrUnsupportedParserName) ||
		errors.Is(err, ErrParserNotImplemented) ||
		// Redelivery cannot supply a user_id; the alarm is already raised.
		errors.Is(err, ErrMissingUserID)
}

func envEnabled(keys ...string) bool {
	for _, key := range keys {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if v == "1" || v == "true" || v == "yes" || v == "y" || v == "on" {
			return true
		}
	}
	return false
}

func envEnabledDefaultTrue(keys ...string) bool {
	for _, key := range keys {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if v == "" {
			continue
		}
		if v == "0" || v == "false" || v == "no" || v == "n" || v == "off" {
			return false
		}
		if v == "1" || v == "true" || v == "yes" || v == "y" || v == "on" {
			return true
		}
	}
	return true
}

func envDurationSeconds(defaultValue time.Duration, keys ...string) time.Duration {
	for _, key := range keys {
		raw := strings.TrimSpace(os.Getenv(key))
		if raw == "" {
			continue
		}
		sec, err := strconv.Atoi(raw)
		if err != nil || sec <= 0 {
			continue
		}
		return time.Duration(sec) * time.Second
	}
	return defaultValue
}

func normalizeStreamName(raw string, fallback string) string {
	v := strings.TrimSpace(raw)
	if v == "" || strings.EqualFold(v, "true") {
		return fallback
	}
	if strings.EqualFold(v, "false") || strings.EqualFold(v, "none") || v == "0" {
		return ""
	}
	return v
}

// defaultStreamNameForSubject derives EnsureStream's fallback stream name
// from the subject it guards, so two callers guarding different subjects
// never collide on the same auto-generated stream name.
func defaultStreamNameForSubject(subject string) string {
	sanitized := invalidConsumerNameCharsRE.ReplaceAllString(strings.TrimSpace(subject), "-")
	sanitized = strings.Trim(sanitized, "-_")
	if sanitized == "" {
		return ""
	}
	return sanitized + "-events"
}

func normalizeConsumerName(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	normalized := invalidConsumerNameCharsRE.ReplaceAllString(v, "-")
	normalized = strings.Trim(normalized, "-_")
	if normalized == "" {
		return ""
	}
	return normalized
}

func NewNATSSubscriber(url string) (*NATSSubscriber, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, fmt.Errorf("nats url is empty")
	}

	logger := loggerutil.CreateDefaultLogger("MID_26041201")

	opts := []nats.Option{}
	if tok := strings.TrimSpace(os.Getenv("NATS_TOKEN")); tok != "" {
		opts = append(opts, nats.Token(tok))
	} else {
		user := strings.TrimSpace(os.Getenv("NATS_USER"))
		pass := strings.TrimSpace(os.Getenv("NATS_PASS"))
		if pass == "" {
			pass = strings.TrimSpace(os.Getenv("NATS_PASSWORD"))
		}
		if user != "" || pass != "" {
			opts = append(opts, nats.UserInfo(user, pass))
		}
	}

	nc, err := nats.Connect(url, opts...)
	if err != nil {
		return nil, fmt.Errorf("connect nats: %w", err)
	}

	return &NATSSubscriber{
		conn:   nc,
		logger: logger,
	}, nil
}

func (s *NATSSubscriber) Close() {
	if s.conn != nil {
		s.conn.Drain()
		s.conn.Close()
	}
}

func (s *NATSSubscriber) Publish(ctx context.Context, subject string, payload []byte) error {
	if s.conn == nil {
		return fmt.Errorf("nats connection is nil")
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return fmt.Errorf("publish subject is empty")
	}
	if err := s.conn.Publish(subject, payload); err != nil {
		return err
	}
	if ctx == nil {
		return s.conn.Flush()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		return s.conn.Flush()
	}
	return s.conn.FlushWithContext(ctx)
}

func (s *NATSSubscriber) Subscribe(ctx context.Context, subject string, durable string, handler func(context.Context, []byte) error) error {
	return s.SubscribeConcurrent(ctx, subject, durable, 1, handler)
}

// SubscribeConcurrent acknowledges only after handler completion and renews the
// acknowledgement deadline while long-running handlers or slot waits are active.
func (s *NATSSubscriber) SubscribeConcurrent(ctx context.Context, subject string, durable string, concurrency int, handler func(context.Context, []byte) error) error {
	if s.conn == nil {
		return fmt.Errorf("nats connection is nil")
	}
	js, err := s.conn.JetStream()
	if err != nil {
		return fmt.Errorf("jetstream context: %w", err)
	}

	subject = strings.TrimSpace(subject)
	durable = strings.TrimSpace(durable)
	if subject == "" {
		return fmt.Errorf("subject is empty")
	}
	normalizedDurable := normalizeConsumerName(durable)
	if durable != "" && normalizedDurable == "" {
		return fmt.Errorf("durable consumer name %q is invalid after normalization", durable)
	}
	if durable != normalizedDurable && normalizedDurable != "" {
		s.logger.Info("normalized invalid durable consumer name",
			"original", durable,
			"normalized", normalizedDurable,
			"subject", subject,
		)
	}
	ackWait := envDurationSeconds(5*time.Minute, "DOC_PROCESSOR_ACK_WAIT_SEC", "FILE_CONVERTER_ACK_WAIT_SEC", "JETSTREAM_ACK_WAIT_SEC")
	allowFallbackDurable := envEnabled("NATS_ALLOW_FALLBACK_DURABLE", "JETSTREAM_ALLOW_FALLBACK_DURABLE")

	// Explicit creation and binding leaves durable state owned by the server,
	// rather than allowing Unsubscribe to delete an implicitly created consumer.
	opts := []nats.SubOpt{nats.ManualAck(), nats.AckExplicit(), nats.AckWait(ackWait)}
	if normalizedDurable != "" {
		stream, err := js.StreamNameBySubject(subject)
		if err != nil {
			return fmt.Errorf("find stream for %s: %w", subject, err)
		}
		if _, err := js.ConsumerInfo(stream, normalizedDurable); errors.Is(err, nats.ErrConsumerNotFound) {
			_, err = js.AddConsumer(stream, &nats.ConsumerConfig{Durable: normalizedDurable, DeliverSubject: nats.NewInbox(), FilterSubject: subject, DeliverPolicy: nats.DeliverNewPolicy, AckPolicy: nats.AckExplicitPolicy, AckWait: ackWait, MaxAckPending: 1000})
			if err != nil {
				return fmt.Errorf("create durable %s: %w", normalizedDurable, err)
			}
		} else if err != nil {
			return fmt.Errorf("inspect durable %s: %w", normalizedDurable, err)
		}
		opts = append(opts, nats.Bind(stream, normalizedDurable))
	} else {
		opts = append(opts, nats.DeliverNew())
	}
	if concurrency < 1 {
		concurrency = 1
	}
	slots := make(chan struct{}, concurrency)

	// inFlight tracks message handlers currently running so shutdown can wait
	// for them instead of abandoning them mid-pipeline (they can run LLM
	// calls for minutes and write to the shared DB pool that the caller
	// closes right after ctx is canceled).
	var inFlight sync.WaitGroup
	cb := func(msg *nats.Msg) {
		if s.DeferDelivery != nil {
			deferred, err := s.DeferDelivery(ctx, msg)
			if err != nil {
				if errors.Is(err, context.Canceled) && ctx.Err() != nil {
					s.logger.Info("paused delivery save canceled (ChenWeb#13) (MID-20261129-66)")
				} else {
					s.logger.Error("failed saving paused delivery (ChenWeb#13) (MID-20261129-68)", "error", err)
				}
				_ = msg.NakWithDelay(30 * time.Second)
				return
			}
			if deferred {
				_ = msg.Ack()
				return
			}
		}
		// Start deadline renewal before waiting for capacity. Long LLM operations
		// must not redeliver the same event while their worker is still active.
		done := make(chan struct{})
		interval := ackWait / 3
		if interval <= 0 {
			interval = time.Second
		}
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					_ = msg.InProgress()
				}
			}
		}()
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			close(done)
			_ = msg.NakWithDelay(30 * time.Second)
			return
		}
		if s.DeferDelivery != nil {
			deferred, err := s.DeferDelivery(ctx, msg)
			if err != nil {
				close(done)
				<-slots
				_ = msg.NakWithDelay(30 * time.Second)
				return
			}
			if deferred {
				close(done)
				<-slots
				_ = msg.Ack()
				return
			}
		}
		inFlight.Add(1)
		go func() {
			defer inFlight.Done()
			defer func() { <-slots }()
			defer close(done)
			payload := msg.Data
			if metadata, err := msg.Metadata(); err == nil {
				payload = llmrun.QueuePayload(payload, metadata.Stream, metadata.Sequence.Stream)
			}
			if err := handler(ctx, payload); err != nil {
				if errors.Is(err, docprocessing.ErrDocumentBusy) {
					// Expected when a duplicate event overlaps an active run: no alarm.
					var delivered uint64 = 1
					if metadata, merr := msg.Metadata(); merr == nil {
						delivered = metadata.NumDelivered
					}
					if delivered < maxBusyTries() {
						if s.logger != nil {
							s.logger.Info("document busy, will retry", "subject", msg.Subject, "delivered", delivered)
						}
						_ = msg.NakWithDelay(30 * time.Second)
						return
					}
					if s.OnBusyExhausted != nil {
						s.OnBusyExhausted(ctx, msg.Data, delivered)
					} else if s.logger != nil {
						s.logger.Error("(MID_26111803) document busy, max tries exceeded", "subject", msg.Subject, "delivered", delivered)
					}
					_ = msg.Ack()
					return
				}
				if s.logger != nil {
					s.logger.Error("(MID_26041120) converter message failed", "subject", msg.Subject, "error", err)
				}
				if shouldAckOnHandlerError(err) {
					_ = msg.Ack()
					return
				}
				_ = msg.NakWithDelay(30 * time.Second)
				return
			}
			_ = msg.Ack()
		}()
	}

	sub, err := js.Subscribe(subject, cb, opts...)
	if err != nil && normalizedDurable != "" && allowFallbackDurable {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "already bound to a subscription") || strings.Contains(msg, "without a deliver group") {
			altDurable := normalizeConsumerName(fmt.Sprintf("%s-%d", normalizedDurable, time.Now().UnixNano()%1_000_000))
			if altDurable != "" && altDurable != normalizedDurable {
				s.logger.Info("retry subscribe with fallback durable consumer name",
					"subject", subject,
					"original_durable", normalizedDurable,
					"fallback_durable", altDurable,
				)
				altOpts := []nats.SubOpt{
					nats.ManualAck(),
					nats.AckExplicit(),
					nats.DeliverNew(),
					nats.AckWait(ackWait),
					nats.Durable(altDurable),
				}
				sub, err = js.Subscribe(subject, cb, altOpts...)
			}
		}
	}
	if err != nil {
		msg := strings.ToLower(err.Error())
		if normalizedDurable != "" && (strings.Contains(msg, "already bound to a subscription") || strings.Contains(msg, "without a deliver group")) {
			return fmt.Errorf(
				"subscribe subject=%s durable=%s: %w (another live consumer likely already owns this durable; stop the old process or enable NATS_ALLOW_FALLBACK_DURABLE=true if you intentionally want a second consumer)",
				subject,
				normalizedDurable,
				err,
			)
		}
		return fmt.Errorf("subscribe subject=%s: %w", subject, err)
	}
	if s.logger != nil {
		s.logger.Info("jetstream subscription active",
			"subject", subject,
			"durable", normalizedDurable,
			"ack_wait", ackWait.String(),
			"fallback_durable_enabled", allowFallbackDurable,
		)
	}
	info, infoErr := sub.ConsumerInfo()
	s.subsMu.Lock()
	if s.consumers == nil {
		s.consumers = map[*nats.Subscription]consumerRef{}
	}
	if infoErr == nil {
		s.consumers[sub] = consumerRef{info.Stream, info.Name}
	}
	s.subs = append(s.subs, sub)
	s.subsMu.Unlock()
	<-ctx.Done()
	_ = sub.Unsubscribe()

	grace := envDurationSeconds(5*time.Minute, "NATS_SUBSCRIBE_SHUTDOWN_GRACE_SEC", "DOC_PROCESSOR_SHUTDOWN_GRACE_SEC")
	if !waitWithGrace(&inFlight, grace) {
		s.logger.Warn("(MID_26071901) in-flight message handlers still running after shutdown grace period; returning anyway",
			"subject", subject, "grace", grace.String())
	}
	return nil
}

// waitWithGrace blocks until wg is fully drained or grace elapses, whichever
// comes first. Returns true if wg drained within the grace period.
func waitWithGrace(wg *sync.WaitGroup, grace time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(grace):
		return false
	}
}

func (s *NATSSubscriber) EnsureStream(streamName string, subject string) error {
	if s.conn == nil {
		return fmt.Errorf("nats connection is nil")
	}
	subject = strings.TrimSpace(subject)
	streamName = normalizeStreamName(streamName, defaultStreamNameForSubject(subject))
	if streamName == "" {
		return nil
	}
	if subject == "" {
		return fmt.Errorf("subject is empty")
	}

	js, err := s.conn.JetStream()
	if err != nil {
		return fmt.Errorf("jetstream context: %w", err)
	}
	autoRecreate := envEnabledDefaultTrue(
		"PARSER_RESULT_CONVERTER_AUTO_RECREATE_STREAM",
		"PDF_RESULT_CONVERTER_AUTO_RECREATE_STREAM",
		"PDF_CONVERTER_AUTO_RECREATE_STREAM",
	)

	ownerStream, err := js.StreamNameBySubject(subject)
	if err == nil && strings.TrimSpace(ownerStream) != "" {
		info, infoErr := js.StreamInfo(ownerStream)
		if infoErr != nil {
			return fmt.Errorf("stream info for subject owner %s: %w", ownerStream, infoErr)
		}
		if info != nil && info.Config.Retention == nats.WorkQueuePolicy {
			if autoRecreate {
				if err := recreateSubjectOwnerStreamAsLimits(js, ownerStream, subject, info.Config); err != nil {
					return err
				}
				return nil
			}
			return fmt.Errorf("subject %s belongs to stream %s with WorkQueuePolicy; recreate it with LimitsPolicy to use DeliverNew", subject, ownerStream)
		}
		return nil
	}
	if err != nil && !errors.Is(err, nats.ErrNoMatchingStream) {
		return fmt.Errorf("lookup stream by subject %s: %w", subject, err)
	}

	if info, err := js.StreamInfo(streamName); err == nil {
		if info != nil && info.Config.Retention == nats.WorkQueuePolicy {
			if autoRecreate {
				if err := recreateSubjectOwnerStreamAsLimits(js, streamName, subject, info.Config); err != nil {
					return err
				}
				return nil
			}
			return fmt.Errorf("stream %s uses WorkQueuePolicy; recreate it with LimitsPolicy to use DeliverNew", streamName)
		}
		return nil
	}

	_, err = js.AddStream(&nats.StreamConfig{
		Name:      streamName,
		Subjects:  []string{subject},
		Retention: nats.LimitsPolicy,
		Storage:   nats.FileStorage,
	})
	if err != nil && !isNonFatalEnsureStreamErr(err) {
		return fmt.Errorf("add stream %s: %w", streamName, err)
	}
	return nil
}

func recreateSubjectOwnerStreamAsLimits(js nats.JetStreamContext, streamName string, subject string, cfg nats.StreamConfig) error {
	streamName = strings.TrimSpace(streamName)
	if streamName == "" {
		return fmt.Errorf("stream name is empty for auto-recreate")
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return fmt.Errorf("subject is empty for auto-recreate")
	}

	if len(cfg.Subjects) != 1 || strings.TrimSpace(cfg.Subjects[0]) != subject {
		return fmt.Errorf("refusing auto-recreate for stream %s: expected exactly one subject %q, got %v", streamName, subject, cfg.Subjects)
	}

	if err := js.DeleteStream(streamName); err != nil {
		return fmt.Errorf("delete stream %s for auto-recreate: %w", streamName, err)
	}

	cfg.Name = streamName
	cfg.Retention = nats.LimitsPolicy
	if strings.TrimSpace(cfg.Subjects[0]) != subject {
		cfg.Subjects = []string{subject}
	}

	if _, err := js.AddStream(&cfg); err != nil {
		return fmt.Errorf("recreate stream %s with LimitsPolicy: %w", streamName, err)
	}
	return nil
}

func isNonFatalEnsureStreamErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	// Non-fatal cases:
	// 1) Target stream already exists.
	return strings.Contains(msg, "already in use")
}

// CheckHealth reports transport and bound subscription health without inspecting
// job duration; intentional off-peak waits and slow providers remain legitimate.
func (s *NATSSubscriber) CheckHealth(ctx context.Context) error {
	if s.conn == nil || !s.conn.IsConnected() {
		return errors.New("NATS is not connected")
	}
	if err := s.conn.FlushWithContext(ctx); err != nil {
		return fmt.Errorf("NATS round trip: %w", err)
	}
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	if len(s.subs) == 0 {
		return errors.New("NATS subscriptions are not ready")
	}
	js, err := s.conn.JetStream()
	if err != nil {
		return err
	}
	for _, sub := range s.subs {
		if !sub.IsValid() {
			return errors.New("NATS subscription is not active")
		}
		ref, ok := s.consumers[sub]
		if !ok {
			return errors.New("NATS consumer identity unavailable")
		}
		info, err := js.ConsumerInfo(ref.stream, ref.name, nats.Context(ctx))
		if err != nil {
			return fmt.Errorf("NATS consumer unavailable: %w", err)
		}
		if !info.PushBound {
			return errors.New("NATS consumer is not bound to its worker")
		}
	}
	return nil
}

// PublishDurable waits for JetStream to persist a replayed delivery.
func (s *NATSSubscriber) PublishDurable(ctx context.Context, subject string, payload []byte) error {
	js, err := s.conn.JetStream()
	if err != nil {
		return err
	}
	_, err = js.Publish(subject, payload, nats.Context(ctx))
	return err
}

// PublishDurableWithID preserves a persisted outbox row's identity across a
// retry after a lost acknowledgement. JetStream deduplicates within its window.
func (s *NATSSubscriber) PublishDurableWithID(ctx context.Context, subject string, payload []byte, messageID string) error {
	js, err := s.conn.JetStream()
	if err != nil {
		return err
	}
	_, err = js.Publish(subject, payload, nats.Context(ctx), nats.MsgId(messageID))
	return err
}

// Connected reports transport readiness without logging connection details.
func (s *NATSSubscriber) Connected() bool { return s != nil && s.conn != nil && s.conn.IsConnected() }

// RequireDurableSubject checks that startup can publish to an existing stream.
// It does not create or alter the operators' stream/consumer configuration.
func (s *NATSSubscriber) RequireDurableSubject(ctx context.Context, subject string) error {
	js, err := s.conn.JetStream()
	if err != nil {
		return err
	}
	_, err = js.StreamNameBySubject(subject, nats.Context(ctx))
	return err
}
