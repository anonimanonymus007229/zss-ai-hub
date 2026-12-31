package provider

import (
	"context"
	"time"
)

type quotaOffsetKey struct{}

// WithQuotaOffset carries the last known clock difference for this request.
// Adapters can resolve relative resets when a response omits its own date.
func WithQuotaOffset(ctx context.Context, offset time.Duration) context.Context {
	if offset == 0 {
		return ctx
	}
	return context.WithValue(ctx, quotaOffsetKey{}, offset)
}

func QuotaOffset(ctx context.Context) time.Duration {
	offset, _ := ctx.Value(quotaOffsetKey{}).(time.Duration)
	return offset
}

// ServerNow accounts for time spent reading the body, verifying the route
// and waiting for the catalog lock after the response headers arrived.
func (r UsageResult) ServerNow() time.Time {
	if r.ServerTime.IsZero() || r.ReceivedAt.IsZero() {
		return r.ServerTime
	}
	return r.ServerTime.Add(time.Since(r.ReceivedAt))
}
