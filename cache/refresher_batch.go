package cache

import (
	"context"
	"fmt"

	"github.com/harness/ff-proxy/v2/domain"
)

// IsBatchable returns true for the messages that HandleBatch knows how to process, which are PATCH and CREATE events
// for features and segments.
func (s Refresher) IsBatchable(msg domain.SSEMessage) bool {
	if msg.Domain != domain.MsgDomainFeature && msg.Domain != domain.MsgDomainSegment {
		return false
	}
	return msg.Event == domain.EventPatch || msg.Event == domain.EventCreate
}

// HandleBatch refreshes the cache for a batch of PATCH/CREATE feature and segment messages. Messages for the same
// environment are refreshed together: every changed flag/segment is fetched from Harness Saas, then the environment's
// collection is read, updated and written back once instead of once per message.
//
// The returned slice has one entry per message in msgs, in the same order. A nil entry means the message has been
// handled, which includes the case where a retryable failure was put on the retry queue.
//
// Messages that aren't PATCH/CREATE feature or segment events get an error, callers should check IsBatchable first.
func (s Refresher) HandleBatch(ctx context.Context, msgs []domain.SSEMessage) []error {
	errs := make([]error, len(msgs))

	type groupKey struct{ domain, env string }
	var order []groupKey
	groups := make(map[groupKey][]int)

	for i, msg := range msgs {
		s.sseMetrics.observeArrival(msg.Domain, msg.Event, msg.RawSize)

		if !s.IsBatchable(msg) {
			errs[i] = fmt.Errorf("%w: cannot batch %q event for domain %q", ErrUnexpectedEventType, msg.Event, msg.Domain)
			continue
		}

		k := groupKey{domain: msg.Domain, env: msg.Environment}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], i)
	}

	for _, k := range order {
		if k.domain == domain.MsgDomainFeature {
			refreshGroup(ctx, msgs, groups[k], errs, s.fetchFeature, s.applyFeatures, s.handleFeatureRefreshFailure)
			continue
		}
		refreshGroup(ctx, msgs, groups[k], errs, s.fetchSegment, s.applySegments, s.handleSegmentRefreshFailure)
	}

	return errs
}

type fetchOutcome[T any] struct {
	val T
	err error
}

// refreshGroup fetches and applies the messages at idxs, which must all be for the same domain and environment. Results
// are reported by writing to errs at each message's index.
//
//   - fetch is called once per distinct identifier, so duplicates in a batch cost one request.
//   - A failed fetch doesn't stop the others from being applied.
//   - apply is called once with everything that was fetched successfully. If it fails, every message that was waiting on
//     it gets the error.
//   - onFail turns a failure for a single message into its final result, e.g. by putting it on the retry queue.
func refreshGroup[T any](
	ctx context.Context,
	msgs []domain.SSEMessage,
	idxs []int,
	errs []error,
	fetch func(ctx context.Context, env, identifier string) (T, error),
	apply func(ctx context.Context, msg domain.SSEMessage, updated []T) error,
	onFail func(msg domain.SSEMessage, err error) error,
) {
	outcomes := make(map[string]fetchOutcome[T], len(idxs))
	updated := make([]T, 0, len(idxs))
	pending := make([]int, 0, len(idxs))

	for _, i := range idxs {
		msg := msgs[i]

		o, seen := outcomes[msg.Identifier]
		if !seen {
			val, err := fetch(ctx, msg.Environment, msg.Identifier)
			o = fetchOutcome[T]{val: val, err: err}
			outcomes[msg.Identifier] = o
			if err == nil {
				updated = append(updated, val)
			}
		}

		if o.err != nil {
			errs[i] = onFail(msg, o.err)
			continue
		}
		pending = append(pending, i)
	}

	if len(pending) == 0 {
		return
	}

	// The last message is only used by apply for metrics labels, any of them would do.
	if err := apply(ctx, msgs[pending[len(pending)-1]], updated); err != nil {
		for _, i := range pending {
			errs[i] = onFail(msgs[i], err)
		}
	}
}
