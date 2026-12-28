// Package sse reads and writes Server-Sent Events as defined by the
// [WHATWG HTML Living Standard].
//
// Use [NewReader] with an io.Reader or [NewHTTPReader] with an HTTP response.
// Range over [Reader.Messages] to receive complete events. Each message owns
// its payload. Breaking the loop leaves the next event available to a later
// iteration. Closing the underlying stream interrupts a blocked read.
//
// [Reader.LastEventID] and [Reader.Retry] expose the state needed to reconnect.
// [Reader.RetryMilliseconds] preserves the exact delay for forwarding.
// An ID takes effect at the next blank line. A valid retry field takes effect
// as soon as its line is read. The caller controls connection lifetime and
// reconnection.
//
// [Writer.Write] sends one event with an optional id field.
// [Writer.WriteComment], [Writer.WriteRetry], and [Writer.WriteLastEventID]
// send heartbeats or change reconnection state without dispatching an event.
// [NewHTTPWriter] flushes each complete frame. A transport failure ends that
// writer's stream.
//
// [WHATWG HTML Living Standard]: https://html.spec.whatwg.org/multipage/server-sent-events.html
package sse
