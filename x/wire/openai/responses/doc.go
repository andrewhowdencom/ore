// Package responses implements the OpenAI Responses HTTP and SSE wire format.
//
// It deliberately contains no OpenAI Platform or ChatGPT product policy.
// Provider packages compose it with an endpoint, authentication, account
// headers, and model-name resolution appropriate to a particular service.
//
// Usage input_tokens already includes cache reads and writes. Output tokens
// already include reasoning. The optional counters in the details objects
// break down those totals; omission and an explicit zero are distinct.
package responses
