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
