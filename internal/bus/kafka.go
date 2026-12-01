package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/kherasam18/ran-insight/internal/model"
)

// KafkaPublisher writes one message per sample, keyed by cell ID so every sample for a cell
// lands on the same partition and is consumed in order.
type KafkaPublisher struct {
	w *kafka.Writer
}

// NewKafkaPublisher creates a publisher for the given brokers and topic.
func NewKafkaPublisher(brokers []string, topic string) *KafkaPublisher {
	return &KafkaPublisher{w: &kafka.Writer{
		Addr:                   kafka.TCP(brokers...),
		Topic:                  topic,
		Balancer:               &kafka.Hash{},
		BatchSize:              1000,
		BatchTimeout:           50 * time.Millisecond,
		RequiredAcks:           kafka.RequireOne,
		Compression:            kafka.Snappy,
		AllowAutoTopicCreation: true,
	}}
}

// Publish writes the batch and waits for the broker to acknowledge it.
func (p *KafkaPublisher) Publish(ctx context.Context, samples []model.Sample) error {
	msgs := make([]kafka.Message, len(samples))
	for i, s := range samples {
		v, err := json.Marshal(s)
		if err != nil {
			return err
		}
		msgs[i] = kafka.Message{Key: []byte(strconv.Itoa(s.CellID)), Value: v, Time: s.Time}
	}
	return p.w.WriteMessages(ctx, msgs...)
}

// Close flushes and closes the writer.
func (p *KafkaPublisher) Close() error { return p.w.Close() }

// KafkaConsumer reads samples as part of a consumer group and commits offsets only after the
// handler succeeds (at-least-once delivery; the store's inserts are idempotent).
type KafkaConsumer struct {
	r         *kafka.Reader
	batchSize int
	maxWait   time.Duration
	log       *slog.Logger
}

// NewKafkaConsumer joins the consumer group on the topic.
func NewKafkaConsumer(brokers []string, topic, group string, log *slog.Logger) *KafkaConsumer {
	return &KafkaConsumer{
		r: kafka.NewReader(kafka.ReaderConfig{
			Brokers:  brokers,
			Topic:    topic,
			GroupID:  group,
			MinBytes: 1,
			MaxBytes: 10 << 20,
			MaxWait:  250 * time.Millisecond,
		}),
		batchSize: 2000,
		maxWait:   300 * time.Millisecond,
		log:       log,
	}
}

// Consume collects messages into batches (up to batchSize, or maxWait after the first message),
// hands each batch to h, then commits the offsets.
func (c *KafkaConsumer) Consume(ctx context.Context, h Handler) error {
	for ctx.Err() == nil {
		msgs, err := c.fetchBatch(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("fetch from kafka: %w", err)
		}
		if len(msgs) == 0 {
			continue
		}
		samples := make([]model.Sample, 0, len(msgs))
		for _, m := range msgs {
			var s model.Sample
			if err := json.Unmarshal(m.Value, &s); err != nil {
				c.log.Warn("skipping malformed message", "offset", m.Offset, "partition", m.Partition, "err", err)
				continue
			}
			samples = append(samples, s)
		}
		if err := h(ctx, samples); err != nil {
			return err
		}
		if err := c.r.CommitMessages(ctx, msgs...); err != nil && ctx.Err() == nil {
			return fmt.Errorf("commit offsets: %w", err)
		}
	}
	return nil
}

func (c *KafkaConsumer) fetchBatch(ctx context.Context) ([]kafka.Message, error) {
	var msgs []kafka.Message
	var deadline time.Time
	for len(msgs) < c.batchSize {
		fctx := ctx
		var cancel context.CancelFunc = func() {}
		if !deadline.IsZero() {
			fctx, cancel = context.WithDeadline(ctx, deadline)
		}
		m, err := c.r.FetchMessage(fctx)
		cancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return msgs, nil // batch window closed
			}
			return msgs, err
		}
		if deadline.IsZero() {
			deadline = time.Now().Add(c.maxWait)
		}
		msgs = append(msgs, m)
	}
	return msgs, nil
}

// Close leaves the consumer group.
func (c *KafkaConsumer) Close() error { return c.r.Close() }
