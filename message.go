package sse

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	colon = ':'
	space = ' '
	nul   = '\x00'

	commentField = ""
	fieldID      = "id"
	fieldEvent   = "event"
	fieldData    = "data"
	fieldRetry   = "retry"
	defaultEvent = "message"
)

// ReceivedMessage pairs an event with the field presence observed by [Reader].
type ReceivedMessage struct {
	Message

	// IDSet reports whether this event block contained a valid id field.
	// An explicit reset or a repeated ID counts. A standalone control
	// block affects the effective ID without setting IDSet on a later event.
	IDSet bool
}

// Message is the effective SSE event. [Writer.Write] sends its exact ID.
//
// Field semantics follow §9.2.6:
//
//   - ID is the effective last-event-ID at dispatch. Received events inherit
//     it until a valid id field changes it. Writing a Message sets that exact
//     ID, including the empty string, so forwarding an event preserves a reset.
//     An ID containing CR, LF, or NUL is invalid on write.
//
//   - Event is the event type. On read it defaults to "message" when the stream
//     omits it. On write, a non-empty Event emits an "event" line; an empty
//     Event omits it. Writing an Event that contains CR or LF is an error.
//
//   - Data is the payload. On read, multiple "data" lines are joined with LF and
//     the trailing LF is stripped. On write, Data is split on any line ending
//     into one "data" line each; an empty Data still emits a single "data:" line
//     so the event is dispatched (an event carrying only a type, e.g. a refresh
//     signal, is therefore expressible). All fields must contain valid UTF-8
//     when written; malformed input bytes are rejected.
type Message struct {
	ID    string
	Event string
	Data  []byte
}

func (m Message) validate() error {
	if err := validateEventID(m.ID); err != nil {
		return err
	}
	if !utf8.ValidString(m.Event) {
		return errors.New("sse: event type is not valid UTF-8")
	}
	if strings.ContainsAny(m.Event, lineEndings) {
		return fmt.Errorf("sse: event type contains CR or LF: %q", m.Event)
	}
	if !utf8.Valid(m.Data) {
		return errors.New("sse: message data is not valid UTF-8")
	}
	return nil
}

func validateEventID(id string) error {
	if !utf8.ValidString(id) {
		return errors.New("sse: event ID is not valid UTF-8")
	}
	if strings.ContainsAny(id, lineEndings+string(nul)) {
		return fmt.Errorf("sse: event ID contains CR, LF, or NUL: %q", id)
	}
	return nil
}
