# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project aims
to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.0] - 2026-12-28

### Breaking changes

Every `Writer` method that sends a frame is now named after writing, and the
reader reports a missing delay explicitly.

| v0.4.0 | v0.5.0 |
| --- | --- |
| `Writer.Comment` | `Writer.WriteComment` |
| `Writer.Retry` | `Writer.WriteRetry` |
| `Writer.RetryMilliseconds` | `Writer.WriteRetryMilliseconds` |
| `Writer.SetLastEventID` | `Writer.WriteLastEventID` |
| `Reader.RetryMilliseconds() string` | `Reader.RetryMilliseconds() (string, bool)` |
| `ErrLineTooLong` | `ErrLineTooLarge` |

- `NewHTTPReader` panics when the response or its body is nil, as the other
  constructors do. It still returns an error for a status or `Content-Type`
  that the server got wrong.
- The text of `ErrEventTooLarge` now names `MaxEventBytes`, the limit that was
  exceeded.

The wire format is unchanged. Upgrade with
`go get github.com/Tangerg/sse@v0.5.0`.

## [0.4.0] - 2026-12-15

### Added

- `Reader.Reconnect` retains committed reconnection state across streams.
- `Reader.MaxBlockBytes` bounds each wire block including ignored fields,
  with `ErrBlockTooLarge` for blocks over budget.

## [0.3.0] - 2026-12-15

### Breaking changes

`Message.ID` is now a `*string`. Omit the field to inherit the checkpoint.
Pass a pointer to set it or a pointer to an empty string to clear it.
`ReceivedMessage` exposes ID, IDSet, Event and Data directly. To forward
the effective ID, write `Message{ID: &msg.ID, Event: msg.Event, Data: msg.Data}`.

## [0.2.0] - 2026-12-12

### Breaking changes

`Reader.Messages` yields `ReceivedMessage` with an embedded `Message`.
Read `IDSet` to distinguish a valid id field in the current block from
an inherited checkpoint. An explicit reset sets `IDSet` even when `ID`
is empty. Existing `msg.ID`, `msg.Event` and `msg.Data` reads keep their
meaning. Use `writer.Write(msg.Message)` to forward the effective event
and change typed iterator consumers to accept `ReceivedMessage`.

Upgrade with `go get github.com/Tangerg/sse@v0.2.0`.

## [0.1.0] - 2026-12-03

Upgrade with `go get github.com/Tangerg/sse@v0.1.0` (Go 1.23 or later).

### Breaking changes and migration from v0.0.6

On the wire, omitting the `id` field lets an event inherit the previous ID.
An empty `id:` field clears that ID when the block ends with a blank line.
After a reset, a reconnecting browser omits the `Last-Event-ID` header until
a new nonempty ID takes effect. [WHATWG HTML §9.2.6](https://html.spec.whatwg.org/multipage/server-sent-events.html#event-stream-interpretation)

- Replace `w.ResetID()` with `w.SetLastEventID("")`. Both write the same
  `id:\n\n` control frame without dispatching a message. To set a checkpoint
  without sending data, pass a nonempty ID to `SetLastEventID`.
- The Go writer now emits the effective `Message.ID` on every call to
  `Write`. In v0.0.6, leaving `ID` empty omitted the field. In v0.1.0, it
  writes `id:` and clears the receiver's ID. Supply the same ID on each
  message that shares a checkpoint. A relay can forward a decoded `Message`
  directly to `Write` and preserve an upstream reset.

For example, these two events share checkpoint `42`. The final call clears it.

```go
for _, payload := range []string{"first", "second"} {
	if err := w.Write(sse.Message{ID: "42", Data: []byte(payload)}); err != nil {
		return err
	}
}
return w.SetLastEventID("")
```

### Added

- `Reader.RetryMilliseconds` and `Writer.RetryMilliseconds` can relay an
  exact decimal reconnection delay, including values beyond Go's duration range.
  `Reader.Retry` limits only the conversion to `time.Duration`.

### Fixed

- `NewHTTPReader` checks the media type of the last supplied `Content-Type`
  header using ASCII case-insensitive matching. MIME parameters do not affect
  event-stream recognition or UTF-8 decoding.
- A partial write, short write, or HTTP flush error ends the writer's stream.
  Later calls return the same error. Validation failures leave the writer usable.
- Complete CR-terminated events arrive immediately on an open stream. A
  following LF is consumed as part of the same terminator.
- Readers preserve transport errors returned with the first bytes and discard
  an unterminated field at EOF or on a transport failure. A final retry field
  requires a line ending to take effect.
- Changes to `Reader.MaxLineBytes` between events apply to the next line.
- `Reader.MaxEventBytes` now accepts decoded payloads exactly at the limit,
  including payloads with multiple data fields.

## [0.0.6] - 2026-08-01

### Changed

- Refactored `Reader` around an unexported single-event parsing primitive while
  keeping `Messages` as the only public consumption API and preserving its
  behavior.
- Simplified line splitting to select the first CR/LF terminator directly while
  preserving adversarial CRLF chunk-boundary handling.
- Replaced the two-pass retry validation/conversion with one saturating decimal
  parser that still validates every byte after overflow.

### Tests

- Pinned the minimum-version CI lane to Go 1.23.0, the exact version promised by
  `go.mod`, rather than floating to the latest Go 1.23 patch release.
- Upgraded the GitHub Actions runtime to `checkout` and `setup-go` v7 and
  disabled the unused module cache for this dependency-free package.

## [0.0.5] - 2026-07-21

### Documentation

- Added Go Reference and CI status badges to the README.

## [0.0.4] - 2026-07-21

### Added

- Exported `ErrLineTooLong`; a line exceeding `Reader.MaxLineBytes` now reports it
  (including the `bufio.ErrTooLong` case), matchable with `errors.Is` and
  symmetric with `ErrEventTooLarge`.
- Runnable, output-verified `Example` functions (reading, writing, comments,
  retry/reset control frames, reconnection state, and the HTTP reader/writer) so
  pkg.go.dev renders documentation that `go test` checks.

### Changed

- Replaced the `int(^uint(0)>>1)` bit-trick with `math.MaxInt` (no behavior
  change).
- Extracted the reader's lazy scanner setup into `initScanner` and flattened the
  dispatch loop's nesting (no behavior change).

## [0.0.3] - 2026-07-20

### Changed (breaking)

- Removed `Message.Retry`; retry is stream-level state exposed exclusively by
  `Reader.Retry` and `Writer.Retry`.
- Renamed `Writer.Message` to `Writer.Write`.
- `NewHTTPWriter` now returns only `*Writer`; nil input is a programmer error and
  panics consistently with `NewWriter`.
- Lowered the minimum Go version from 1.26 to 1.23, the first release with
  range-over-function iterators.

### Fixed

- `Reader.MaxLineBytes` now accepts a line whose content is exactly at the
  configured limit for LF, CR, and CRLF endings.
- `Reader` now applies the Encoding Standard's UTF-8 replacement decoder,
  including stripping exactly one leading BOM; malformed subsequences become
  `U+FFFD` instead of leaking invalid bytes to messages.
- `NewHTTPReader` now rejects non-200 responses as required by EventSource
  response processing.
- `Writer` now rejects invalid UTF-8 before writing, so it cannot emit an event
  stream that violates the protocol's UTF-8 requirement.

### Tests

- Protocol vectors now cover the WHATWG examples and Web Platform Tests field
  parsing/BOM cases, malformed UTF-8, field state transitions, EOF behavior,
  MIME/status validation, size limits, and transport failures.
- The package test suite reaches 100% statement coverage.

## [0.0.2] - 2026-07-10

This release is a breaking redesign of the v0.0.1 API into a small, reliable
single-package SSE codec plus a light HTTP adapter.

### Changed (breaking)

- Reading is now `Reader.Messages() iter.Seq2[Message, error]` — the
  `context.Context` parameter was removed. To interrupt a blocked read, close
  the underlying reader; to stop consuming, break the range loop.
- Writing is now `Writer.Message(Message) error` and `Writer.Comment(string) error`
  without a `context.Context` parameter.
- `Writer.Message` always emits a `data:` line, so an event carrying only a type
  is dispatched by the receiver (previously an empty `Data` produced no event).
- `Reader.MaxLineBytes` (field) replaces the `*Size` constructors.
- `retry` is treated as stream-level state per §9.2.6: it persists across events
  and is reported on every `Message`, rather than being reset on each dispatch.
- Minimum Go version raised to 1.26.

### Added

- `Reader.LastEventID()` and `Reader.Retry()` expose reconnection state — set
  even by standalone `id:`/`retry:` frames that dispatch no event.
- `Reader.MaxEventBytes` and `ErrEventTooLarge` bound the total data buffered for
  a single event (checked before buffering; the error is terminal).
- `Writer.Retry(time.Duration)` and `Writer.ResetID()` emit standalone control
  frames.
- `LICENSE` (MIT), CI workflow, and fuzz tests (reader, round-trip, chunking).

### Fixed

- `Content-Type` is parsed with `mime.ParseMediaType` (case-insensitive, params
  handled) instead of a raw prefix match.
- HTTP flushing uses `http.ResponseController` (unwraps middleware, surfaces
  flush errors); the hop-by-hop `Connection` header is no longer set.
- `Writer` rejects an `ID` containing CR/LF/NUL, an `Event` containing CR/LF, and
  a negative `Retry`, rather than silently altering or omitting them.
- `retry` values are validated as complete ASCII-digit strings before parsing,
  and an overflowing value is clamped instead of wrapping negative.
- Short writes are reported as `io.ErrShortWrite`.

## [0.0.1]

Initial release.

[0.0.2]: https://github.com/Tangerg/sse/releases/tag/v0.0.2
[0.0.1]: https://github.com/Tangerg/sse/releases/tag/v0.0.1
[Unreleased]: https://github.com/Tangerg/sse/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/Tangerg/sse/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/Tangerg/sse/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/Tangerg/sse/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Tangerg/sse/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Tangerg/sse/compare/v0.0.6...v0.1.0
[0.0.6]: https://github.com/Tangerg/sse/compare/v0.0.5...v0.0.6
[0.0.5]: https://github.com/Tangerg/sse/compare/v0.0.4...v0.0.5
[0.0.4]: https://github.com/Tangerg/sse/compare/v0.0.3...v0.0.4
[0.0.3]: https://github.com/Tangerg/sse/compare/v0.0.2...v0.0.3
