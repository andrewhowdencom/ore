// Package chatcompletions implements a provider adapter for OpenAI-compatible chat
// completions APIs.
//
// It uses the official OpenAI Go SDK and supports custom base URLs for
// local proxies or alternative endpoints.
//
// # Authentication
//
// WithAPIKey configures a static bearer credential. WithBearerTokenSource
// accepts an application-owned function that supplies the current credential
// for each HTTP attempt, which supports OAuth and workload identity tokens.
// Authorization grants, refresh, and persistence remain outside this wire.
// The configured API endpoint must accept the returned credential.
//
// # Reasoning
//
// The provider surfaces one per-invocation option for reasoning
// configuration. WithThinkingLevel(provider.ThinkingLevel) is the
// portable, qualitative knob; the adapter maps it to OpenAI's
// reasoning_effort field at request time as follows:
//
//	off     -> (no field; reasoning disabled)
//	minimal -> low
//	low     -> low
//	medium  -> medium
//	high    -> high
//	max     -> high  (clamped; OpenAI does not support higher)
//
// The empty level and unknown levels are treated as off for forward
// compatibility with future framework-level additions.
//
// # Cache control
//
// The provider surfaces two per-invocation options for prompt-cache
// affinity, plus usage reading on the response side. Their behavior
// varies by host because OpenAI native, OpenRouter, and
// Anthropic-via-OpenRouter each model prompt caching differently.
//
// WithSessionID(string) sets the request's prompt_cache_key. WithCacheControl()
// emits Anthropic-style cache_control:{type:ephemeral} blocks on the
// system message, the last tool definition, and the last user/assistant
// text content part. The provider emits at most one final usage artifact.
// Chat Completions prompt_tokens includes cache reads and writes; completion_tokens
// includes reasoning. Missing breakdown counters stay unknown, while explicitly
// reported zeros are preserved.
//
//   - OpenAI native: WithSessionID is honored (prompt_cache_key enables
//     prefix-routing affinity). WithCacheControl is a no-op: the host
//     ignores cache_control blocks. CacheReadInputTokens is populated from
//     usage.prompt_tokens_details.cached_tokens when reported.
//   - OpenRouter: WithSessionID is honored. WithCacheControl is honored
//     and produces full Anthropic-style cache discounts on hosts that
//     proxy to Anthropic, or partial discounts on the few OpenRouter
//     models that surface cache metrics. CacheReadInputTokens and
//     CacheWriteInputTokens use prompt_tokens_details.cached_tokens and cache_write_tokens, or the
//     top-level cache_read_input_tokens and cache_creation_input_tokens
//     extensions when present.
//   - Anthropic-via-OpenRouter: identical to OpenRouter above.
//   - Other openai-compatible hosts: best-effort. The provider uses
//     SetExtraFields to inject cache_control and reasoning blocks, so
//     unknown fields are dropped by the host. No regression for users
//     that do not call WithCacheControl.
package chatcompletions
