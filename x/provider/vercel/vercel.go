package vercel

import (
	"github.com/andrewhowdencom/ore/provider"
	openaiwire "github.com/andrewhowdencom/ore/x/wire/openai/chatcompletions"
)

// Option configures a Vercel AI Gateway provider.
type Option func(*config)

type config struct {
	attemptObserver provider.AttemptObserver
}

// WithAttemptObserver observes one completed model attempt per invocation.
func WithAttemptObserver(observer provider.AttemptObserver) Option {
	return func(c *config) { c.attemptObserver = observer }
}

// nameResolver looks up the canonical spec name in the generated
// lookup table and returns the Vercel AI Gateway wire name. On miss
// it returns the canonical name verbatim so callers can still
// request a model by its gateway id (e.g. for models that have not
// yet been added to the catalog).
func nameResolver(canonical string) string {
	if v, ok := nameLookup[canonical]; ok {
		return v
	}
	return canonical
}

// New constructs a Vercel AI Gateway provider backed by the OpenAI
// wire. The wire's base-URL inspection selects bearer-token auth
// automatically; the name-resolver is the only first-party
// customization.
//
// The returned value implements [provider.Provider] but is the
// wire's concrete *Provider type; callers should depend on the
// interface.
func New(apiKey string, opts ...Option) (provider.Provider, error) {
	var cfg config
	for _, opt := range opts {
		opt(&cfg)
	}
	return openaiwire.New(
		openaiwire.WithAttemptObserver("vercel", cfg.attemptObserver),
		openaiwire.WithAPIKey(apiKey),
		openaiwire.WithBaseURL(openaiBaseURL),
		openaiwire.WithNameResolver(nameResolver),
	)
}
