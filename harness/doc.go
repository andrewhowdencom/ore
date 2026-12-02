// Package harness provides multi-conduit orchestration for ore agent
// applications. A Host runs registered conduits concurrently and signals
// them to shut down together.
//
// Use New to create a Host, Add to register conduits, and Run to start
// all registered conduits. Run blocks until the context is cancelled or
// any conduit returns a non-nil error.
package harness
