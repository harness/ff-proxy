package stream

import (
	"context"
	"sync"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/log"
)

// BatchHandler is a MessageHandler that can also handle a batch of messages in one go. It's implemented by
// cache.Refresher.
type BatchHandler interface {
	domain.MessageHandler

	// IsBatchable reports whether msg can be passed to HandleBatch.
	IsBatchable(msg domain.SSEMessage) bool

	// HandleBatch handles the messages and returns one error per message, in the same order. A nil error means that
	// the message was handled.
	HandleBatch(ctx context.Context, msgs []domain.SSEMessage) []error
}

// CoalescerMetrics records how much work the Coalescer saves.
type CoalescerMetrics struct {
	coalesced *prometheus.CounterVec
	batchSize prometheus.Histogram
}

// NewCoalescerMetrics creates the CoalescerMetrics and registers them with r.
func NewCoalescerMetrics(r prometheus.Registerer) *CoalescerMetrics {
	m := &CoalescerMetrics{
		coalesced: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "ff_proxy_sse_events_coalesced",
			Help: "Number of SSE events that were dropped because a newer event for the same flag or segment arrived before they were handled, or because the flag or segment was deleted",
		}, []string{"domain"}),
		batchSize: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "ff_proxy_sse_refresh_batch_size",
			Help:    "Number of distinct flag and segment events refreshed together in one batch",
			Buckets: []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000},
		}),
	}
	r.MustRegister(m.coalesced, m.batchSize)
	return m
}

func (m *CoalescerMetrics) observeCoalesced(domain string) {
	if m == nil {
		return
	}
	m.coalesced.WithLabelValues(domain).Inc()
}

func (m *CoalescerMetrics) observeBatch(size int) {
	if m == nil {
		return
	}
	m.batchSize.Observe(float64(size))
}

// WithCoalescerMetrics sets the metrics that the Coalescer records to.
func WithCoalescerMetrics(m *CoalescerMetrics) func(*Coalescer) {
	return func(c *Coalescer) {
		c.metrics = m
	}
}

type coalesceKey struct {
	domain     string
	env        string
	identifier string
}

func keyFor(msg domain.SSEMessage) coalesceKey {
	return coalesceKey{domain: msg.Domain, env: msg.Environment, identifier: msg.Identifier}
}

// Coalescer is a MessageHandler that sits in front of the code that refreshes the cache and cuts down the work done
// when lots of SSE events arrive in quick succession.
//
// For every PATCH/CREATE feature or segment event the cache refresh fetches the flag from Harness Saas and rewrites
// the whole environment's collection in the cache, which is expensive for large environments. The Coalescer
// makes that cheaper in two ways:
//
//  1. Latest wins. Events are queued per (domain, environment, identifier). If another event for the same flag or
//     segment arrives before the queued one is handled, the queued one is dropped. The refresh always fetches the
//     latest state, so nothing is lost.
//  2. Batching. A single worker takes everything that's queued, refreshes it as one batch so each environment's
//     collection is only written once, and then forwards the events on.
//
// There's no fixed delay. When the worker is idle an event is handled straight away, events that arrive while a batch
// is being refreshed are queued and make up the next batch. So the more load there is, the bigger the batches are.
//
// Ordering is preserved where it matters. A DELETE drops the queued events for the flag or segment it deletes and is
// then handled right away. Any other event, e.g. an environment being removed, waits for everything queued before it
// to be handled and is then handled itself. Only one batch or event is ever being handled at a time.
//
// Events are forwarded once the cache has been refreshed, the same as they are when handled one by one, and events that
// were dropped are not forwarded.
type Coalescer struct {
	log     log.Logger
	ctx     context.Context
	handler BatchHandler
	forward domain.MessageHandler
	metrics *CoalescerMetrics

	// processMu makes sure only one batch or event is being handled at any time
	processMu sync.Mutex

	// mu protects pending and order
	mu      sync.Mutex
	pending map[coalesceKey]domain.SSEMessage
	// order is the order in which keys were first queued. It can hold keys that are no longer in pending (they were
	// dropped by a delete) and can hold a key twice (it was deleted and then queued again), so it's only ever used
	// together with pending.
	order []coalesceKey

	wake chan struct{}
}

// NewCoalescer creates a Coalescer and starts the worker that handles queued events. The worker runs until ctx is
// cancelled, ctx is also the context that queued events are handled with.
//
// handler refreshes the cache and forward is called for each message the handler has handled successfully.
func NewCoalescer(ctx context.Context, l log.Logger, handler BatchHandler, forward domain.MessageHandler, options ...func(*Coalescer)) *Coalescer {
	c := &Coalescer{
		log:     l.With("component", "Coalescer"),
		ctx:     ctx,
		handler: handler,
		forward: forward,
		pending: make(map[coalesceKey]domain.SSEMessage),
		wake:    make(chan struct{}, 1),
	}

	for _, opt := range options {
		opt(c)
	}

	go c.run()
	return c
}

// HandleMessage makes Coalescer implement the MessageHandler interface.
//
// Events that can be batched are queued and nil is returned straight away, so errors from refreshing the cache for
// them are logged rather than returned.
func (c *Coalescer) HandleMessage(ctx context.Context, msg domain.SSEMessage) error {
	if c.handler.IsBatchable(msg) {
		c.enqueue(msg)
		return nil
	}

	if isFlagOrSegmentDelete(msg) {
		// Whatever was queued for this flag or segment is out of date now. Anything queued for other flags and segments
		// can stay queued as their order relative to this delete doesn't matter.
		c.drop(keyFor(msg))
	} else {
		// Everything else could affect, or be affected by, the queued events, e.g. an environment being removed, so
		// they have to be handled first.
		c.processPending(ctx)
	}

	return c.handleOne(ctx, msg)
}

func isFlagOrSegmentDelete(msg domain.SSEMessage) bool {
	return (msg.Domain == domain.MsgDomainFeature || msg.Domain == domain.MsgDomainSegment) && msg.Event == domain.EventDelete
}

func (c *Coalescer) enqueue(msg domain.SSEMessage) {
	k := keyFor(msg)

	c.mu.Lock()
	if _, ok := c.pending[k]; ok {
		c.metrics.observeCoalesced(msg.Domain)
		c.log.Debug("dropping queued sse event as a newer one arrived", "domain", msg.Domain, "environment", msg.Environment, "identifier", msg.Identifier)
	} else {
		c.order = append(c.order, k)
	}
	c.pending[k] = msg
	c.mu.Unlock()

	// A signal might already be waiting, in which case the worker will pick this event up anyway
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Coalescer) drop(k coalesceKey) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.pending[k]; ok {
		delete(c.pending, k)
		c.metrics.observeCoalesced(k.domain)
	}
}

// drain takes everything that's queued.
func (c *Coalescer) drain() []domain.SSEMessage {
	c.mu.Lock()
	defer c.mu.Unlock()

	msgs := make([]domain.SSEMessage, 0, len(c.pending))
	for _, k := range c.order {
		// Taking the message out means a key that's in order twice is only returned once
		if msg, ok := c.pending[k]; ok {
			msgs = append(msgs, msg)
			delete(c.pending, k)
		}
	}
	c.order = c.order[:0]

	return msgs
}

func (c *Coalescer) run() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
			c.processPending(c.ctx)
		}
	}
}

// processPending refreshes everything that's queued as a single batch and forwards the events that were handled.
func (c *Coalescer) processPending(ctx context.Context) {
	c.processMu.Lock()
	defer c.processMu.Unlock()

	// Taking the queue while holding processMu means that anything that was queued before we got the lock gets handled.
	msgs := c.drain()
	if len(msgs) == 0 {
		return
	}

	c.metrics.observeBatch(len(msgs))
	errs := c.handler.HandleBatch(ctx, msgs)

	if len(errs) != len(msgs) {
		// Shouldn't happen, but we can't tell which messages were handled so don't forward any of them
		c.log.Error("batch handler returned an unexpected number of results", "messages", len(msgs), "results", len(errs))
		return
	}

	for i, msg := range msgs {
		if errs[i] != nil {
			c.log.Warn("failed to handle sse event", "domain", msg.Domain, "event", msg.Event, "environment", msg.Environment, "identifier", msg.Identifier, "err", errs[i])
			continue
		}

		if err := c.forward.HandleMessage(ctx, msg); err != nil {
			c.log.Warn("failed to forward sse event", "domain", msg.Domain, "event", msg.Event, "environment", msg.Environment, "identifier", msg.Identifier, "err", err)
		}
	}
}

// handleOne handles a single message that can't be batched and forwards it if it was handled.
func (c *Coalescer) handleOne(ctx context.Context, msg domain.SSEMessage) error {
	c.processMu.Lock()
	defer c.processMu.Unlock()

	if err := c.handler.HandleMessage(ctx, msg); err != nil {
		return err
	}
	return c.forward.HandleMessage(ctx, msg)
}
