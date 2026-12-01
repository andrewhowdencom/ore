# Provider token usage

An `artifact.Usage` is a final report for **one model inference**, not an entire user turn. A tool loop can produce several reports. No report, or a missing counter in a report, means the measurement is unavailable. A reported zero is still a measurement and survives JSON serialization and ledger reloads.

## Counts

| Field | Meaning |
| --- | --- |
| `input_tokens` | All input tokens, including tokens read from or written to cache. |
| `output_tokens` | All output tokens, including reasoning. |
| `cache_read_input_tokens` | Input tokens read from cache. |
| `cache_write_input_tokens` | Input tokens used to write cache entries. |
| `reasoning_output_tokens` | Output tokens used for reasoning. |

Cache and reasoning counts are breakdowns. Do not add them to the inclusive counts. `Usage.TotalTokens()` returns input plus output only when both counts are available and the sum fits in an `int`.

| Wire | How the adapter obtains inclusive input |
| --- | --- |
| OpenAI Responses (also Codex) | Uses `usage.input_tokens`; cache breakdowns are in `input_tokens_details`. |
| OpenAI Chat Completions | Uses `usage.prompt_tokens`; cache breakdowns are in `prompt_tokens_details` or in supported top-level extensions. Neither is added to the input count. |
| Anthropic Messages | Adds `input_tokens`, `cache_read_input_tokens`, and `cache_creation_input_tokens`. Usage can arrive in both `message_start` and `message_delta`. If any component is unreported, inclusive input stays unknown. |

## Reuse and totals

For one inference, divide cache reads by inclusive input when both are known and input is positive. For multiple calls, sum the numerator and denominator over the **same calls with both measurements**, then divide. A measured zero is included; an unreported counter is not treated as a miss.

`usage.Track()` adds latest-inference counts, observed totals, and coverage to a step. An incomplete report reduces coverage, and a call without a report clears the latest counts. These numbers reflect usage observed by this step, not billing: retries or failed calls may incur charges without reporting usage. Tracking does not backfill totals from saved history.

The HTTP conduit carries canonical counters under `usage` in usage events and completed turns. Prefer that payload as a whole; the older top-level numeric keys are a compatibility projection and cannot represent unknown. New ledger records use only the canonical fields. Older records are not migrated and cannot recover previously discarded or ambiguously defined counters.

## Observe usage per attempt

Use `WithAttemptObserver` on a provider constructor to track model calls that
may not appear in a conversation ledger: retries, compaction, subagent calls,
and failed or canceled streams. A direct wire adapter takes an explicit service
label as well. This works without a tracer, loop subscription, or saved turns.

The callback receives the caller context and a `provider.Attempt`: an opaque
ID, service label, resolved request model (if known), outcome, and normalized
usage. It runs once per concrete wire invocation, after streaming and before
`Invoke` returns, including on cancellation and failures before HTTP dispatch.
An all-unknown report means no supported counts were obtained. A failed or
canceled report may contain partial measurements; it is not a billing receipt.
The counters are independent of any `Usage` artifact sent to the caller. Don't
sum both sources for the same inference.

For example, attach a collector to a support agent's provider and tag the
context at the call site. The service wrapper sets the `openai` service label;
the application supplies its own thread and call-type attribution.

```go
// Import context, plus ore's agent, cognitive, ledger, loop, models, provider,
// x/provider/openai, and x/provider/retry packages.
func answerTicket(ctx context.Context, apiKey, threadID string, state ledger.State,
    enqueue func(string, provider.Attempt),
) error {
    p, err := openai.New(openai.WithAPIKey(apiKey),
        openai.WithAttemptObserver(func(ctx context.Context, a provider.Attempt) {
            id, _ := loop.ThreadIDFrom(ctx)
            enqueue(id, a)
        }),
    )
    if err != nil {
        return err
    }
    support := agent.New("support",
        agent.WithProvider(retry.New(p)),
        agent.WithPattern(&cognitive.SingleShot{}),
        agent.WithSpec(models.Spec{Name: "gpt-4o"}),
        agent.WithState(state),
    )
    defer support.Close()
    _, err = support.Run(loop.WithThreadID(ctx, threadID), state)
    return err
}
```

Keep the callback prompt and safe for concurrent calls. It may receive a
canceled context; retain its values for attribution, but use an
application-owned context for any durable write. Do not wait for the caller to
close the artifact channel inside the callback: `Invoke` has not returned yet.

The [retry decorator](../../x/provider/retry/README.md) decides whether another
attempt runs; it does not emit a second observation. Canceling during backoff
adds no unsent attempt. Retries inside gateways or caller-supplied transports
are not observed separately.
