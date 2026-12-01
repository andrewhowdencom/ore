package minimax

import (
	"github.com/andrewhowdencom/ore/provider"
	anthropicwire "github.com/andrewhowdencom/ore/x/wire/anthropic"
	openaiwire "github.com/andrewhowdencom/ore/x/wire/openai/chatcompletions"
)

// Option configures a MiniMax provider.
type Option func(*config)

type config struct {
	attemptObserver provider.AttemptObserver
}

// WithAttemptObserver observes one completed model attempt per invocation.
func WithAttemptObserver(observer provider.AttemptObserver) Option {
	return func(c *config) { c.attemptObserver = observer }
}

// identityResolver returns its input unchanged. It is exported so
// callers can compose their own resolvers on top of the identity
// default (e.g. `func(canonical string) string { if mapped, ok := table[canonical]; ok { return mapped }; return identity(canonical) }`).
func identityResolver(canonical string) string {
	return canonical
}

// NewAnthropic constructs a provider speaking the Anthropic Messages
// API on api.minimax.io. The returned provider applies an identity
// name resolver so that canonical spec names from the ore catalog
// are forwarded verbatim to the upstream host.
//
// The wire's [github.com/andrewhowdencom/ore/x/wire/anthropic.WithNameResolver]
// option remains the escape hatch when the upstream adopts aliases.
func NewAnthropic(apiKey string, opts ...Option) (provider.Provider, error) {
	var cfg config
	for _, opt := range opts {
		opt(&cfg)
	}
	return anthropicwire.New(
		anthropicwire.WithAttemptObserver("minimax", cfg.attemptObserver),
		anthropicwire.WithAPIKey(apiKey),
		anthropicwire.WithBaseURL(anthropicBaseURL),
		anthropicwire.WithNameResolver(identityResolver),
	)
}

// NewOpenAI constructs a provider speaking the OpenAI Chat Completions
// API on api.minimax.io. The returned provider applies an identity
// name resolver so that canonical spec names from the ore catalog
// are forwarded verbatim to the upstream host.
//
// The wire's [github.com/andrewhowdencom/ore/x/wire/openai/chatcompletions.WithNameResolver]
// option remains the escape hatch when the upstream adopts aliases.
func NewOpenAI(apiKey string, opts ...Option) (provider.Provider, error) {
	var cfg config
	for _, opt := range opts {
		opt(&cfg)
	}
	return openaiwire.New(
		openaiwire.WithAttemptObserver("minimax", cfg.attemptObserver),
		openaiwire.WithAPIKey(apiKey),
		openaiwire.WithBaseURL(openaiBaseURL),
		openaiwire.WithNameResolver(identityResolver),
	)
}
