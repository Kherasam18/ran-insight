// Package bus moves KPI samples from the simulator to the ingest service.
// Kafka is used in a real deployment; the in-memory bus runs everything in one process.
package bus

import (
	"context"

	"github.com/kherasam18/ran-insight/internal/model"
)

// Publisher sends batches of samples.
type Publisher interface {
	Publish(ctx context.Context, samples []model.Sample) error
	Close() error
}

// Handler processes one batch. Returning an error stops consumption so the batch is not acknowledged.
type Handler func(ctx context.Context, samples []model.Sample) error

// Consumer delivers batches to a handler until ctx is cancelled.
type Consumer interface {
	Consume(ctx context.Context, h Handler) error
	Close() error
}

// Memory is an in-process bus backed by a buffered channel. It implements Publisher and Consumer.
type Memory struct {
	ch chan []model.Sample
}

// NewMemory returns an in-memory bus that buffers up to capacity batches.
func NewMemory(capacity int) *Memory {
	return &Memory{ch: make(chan []model.Sample, capacity)}
}

// Publish blocks when the buffer is full, which gives natural back-pressure.
func (m *Memory) Publish(ctx context.Context, samples []model.Sample) error {
	select {
	case m.ch <- samples:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Consume calls h for every published batch.
func (m *Memory) Consume(ctx context.Context, h Handler) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case batch := <-m.ch:
			if err := h(ctx, batch); err != nil {
				return err
			}
		}
	}
}

// Close is a no-op for the in-memory bus.
func (m *Memory) Close() error { return nil }
