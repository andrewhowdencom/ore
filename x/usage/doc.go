// Package usage tracks normalized provider usage and emits loop.PropertiesEvent
// updates for the latest inference and the usage observed by the current step.
// Install it once per session with loop.New(usage.Track()). It does not
// backfill session totals from history or account for provider retry attempts.
//
// Latest counts are published as sent, received, thinking, cache_read, and
// cache_write. Unknown values clear the property; a known zero is shown.
// The total and cache_reuse properties summarize observed calls, with
// total_coverage and cache_reuse_coverage labels when some calls lack data.
// These numbers describe reported usage, not charges.
package usage
