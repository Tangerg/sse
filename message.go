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

// ReceivedMessage contains one dispatched event. ID is the effective
// last-event-ID, including a checkpoint inherited from an earlier block.
// IDSet reports whether this block contained a valid id field, even if
// it repeated or reset the previous value.
type ReceivedMessage struct {
	ID    string
	IDSet bool
	Event string
	Data  []byte
}

// Message describes the fields of one outbound event. A nil ID omits the
// id field, preserving the receiver's checkpoint. A pointer to an empty
// string resets it. A non-empty Event sets the event type. Data is split
// at line endings and always produces at least one data field.
type Message struct {
	ID    *string
	Event string
	Data  []byte
}

func (m Message) validate() error {
	if m.ID != nil {
		if err := validateEventID(*m.ID); err != nil {
			return err
		}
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
