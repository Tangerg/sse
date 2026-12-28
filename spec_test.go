package sse

import (
	"strings"
	"testing"
	"time"
)

// Wire fixtures follow WHATWG HTML §9.2.5–6 and the EventSource Web Platform Tests.
func TestSpec_FieldNameCaseSensitive(t *testing.T) {
	r := NewReader(strings.NewReader("DATA: x\nEvent: y\nID: 1\nRETRY: 1000\ndata: probe\n\n"))
	msgs, err := collectMessages(r)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := describe(msgs), describe([]ReceivedMessage{{Event: "message", Data: []byte("probe")}}); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if d, ok := r.Retry(); ok {
		t.Errorf("Retry() = (%v, true), want (_, false)", d)
	}
}

func TestSpec_UnknownFieldIgnored(t *testing.T) {
	msgs := requireMessages(t, "foo: bar\nbaz: qux\ndata: hello\n\n", 1)
	if got := string(msgs[0].Data); got != "hello" {
		t.Errorf("data = %q, want %q", got, "hello")
	}
}

func TestSpec_SingleLeadingSpace(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no_space", "data:test\n\n", "test"},
		{"one_space", "data: test\n\n", "test"},
		{"two_spaces", "data:  test\n\n", " test"},
		{"three_spaces", "data:   test\n\n", "  test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msgs := requireMessages(t, tc.in, 1)
			if got := string(msgs[0].Data); got != tc.want {
				t.Errorf("data = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSpec_ValueContainsColons(t *testing.T) {
	msgs := requireMessages(t, "data: a:b:c\n\n", 1)
	if got := string(msgs[0].Data); got != "a:b:c" {
		t.Errorf("data = %q, want %q", got, "a:b:c")
	}
}

func TestSpec_BareDataLineDispatchesEmptyData(t *testing.T) {
	msgs := requireMessages(t, "data\n\n", 1)
	if got := string(msgs[0].Data); got != "" {
		t.Errorf("data = %q, want empty string", got)
	}
}

func TestSpec_TwoBareDataLinesProduceNewline(t *testing.T) {
	msgs := requireMessages(t, "data\ndata\n\n", 1)
	if got := string(msgs[0].Data); got != "\n" {
		t.Errorf("data = %q, want %q", got, "\n")
	}
}

func TestSpec_EmptyIDResetsLastEventID(t *testing.T) {
	in := "id: 1\ndata: first\n\nid\ndata: second\n\ndata: third\n\n"
	msgs := requireMessages(t, in, 3)
	for i, want := range []string{"1", "", ""} {
		if msgs[i].ID != want {
			t.Errorf("msgs[%d].ID = %q, want %q", i, msgs[i].ID, want)
		}
	}
}

func TestSpec_IDWithEmptyValueAfterColon(t *testing.T) {
	msgs := requireMessages(t, "id: 1\ndata: first\n\nid:\ndata: second\n\n", 2)
	if msgs[0].ID != "1" || msgs[1].ID != "" {
		t.Errorf("IDs = [%q, %q], want [%q, %q]", msgs[0].ID, msgs[1].ID, "1", "")
	}
}

func TestSpec_NULLIDPreservesPreviousValue(t *testing.T) {
	in := "id: before\ndata: first\n\nid: bad\x00id\ndata: second\n\n"
	msgs := requireMessages(t, in, 2)
	if msgs[1].ID != "before" {
		t.Errorf("second ID = %q, want %q", msgs[1].ID, "before")
	}
}

func TestSpec_LaterIDWins(t *testing.T) {
	msgs := requireMessages(t, "id: first\nid: second\ndata: x\n\n", 1)
	if msgs[0].ID != "second" {
		t.Errorf("ID = %q, want %q", msgs[0].ID, "second")
	}
}

func TestSpec_RetryRequiresOnlyDigits(t *testing.T) {
	cases := []struct{ name, line string }{
		{"empty_value", "retry: \n"},
		{"empty_value_no_space", "retry:\n"},
		{"negative", "retry: -100\n"},
		{"plus_sign", "retry: +100\n"},
		{"trailing_letter", "retry: 100ms\n"},
		{"leading_letter", "retry: a100\n"},
		{"fractional", "retry: 1.5\n"},
		{"hex", "retry: 0xff\n"},
		{"overflow_with_letter_suffix", "retry: 999999999999999999999999x\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(strings.NewReader(tc.line + "data: x\n\n"))
			msgs, err := collectMessages(r)
			if err != nil {
				t.Fatal(err)
			}
			if len(msgs) != 1 {
				t.Fatalf("got %d messages, want 1", len(msgs))
			}
			if retry, ok := r.Retry(); ok {
				t.Errorf("Retry() = (%v, %v), want (_, false)", retry, ok)
			}
		})
	}
}

func TestSpec_RetryAcceptsLeadingZeros(t *testing.T) {
	r := NewReader(strings.NewReader("retry: 003000\ndata: x\n\n"))
	if _, err := collectMessages(r); err != nil {
		t.Fatal(err)
	}
	if retry, ok := r.Retry(); !ok || retry != 3*time.Second {
		t.Errorf("Retry() = (%v, %v), want (3s, true)", retry, ok)
	}
}

func TestSpec_RetryPersistsAcrossEvents(t *testing.T) {
	r := NewReader(strings.NewReader("retry: 5000\ndata: first\n\ndata: second\n\n"))
	var count int
	for _, err := range r.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		count++
		if retry, ok := r.Retry(); !ok || retry != 5*time.Second {
			t.Errorf("event %d: Retry() = (%v, %v), want (5s, true)", count, retry, ok)
		}
	}
	if count != 2 {
		t.Fatalf("got %d messages, want 2", count)
	}
}

func TestSpec_InvalidRetryPreservesPreviousValue(t *testing.T) {
	r := NewReader(strings.NewReader("retry: 1000\nretry: invalid\ndata: x\n\n"))
	if _, err := collectMessages(r); err != nil {
		t.Fatal(err)
	}
	if retry, ok := r.Retry(); !ok || retry != time.Second {
		t.Errorf("Retry() = (%v, %v), want (1s, true)", retry, ok)
	}
}

func TestSpec_RetryZeroIsSet(t *testing.T) {
	r := NewReader(strings.NewReader("retry: 0\n"))
	if _, err := collectMessages(r); err != nil {
		t.Fatal(err)
	}
	if retry, ok := r.Retry(); !ok || retry != 0 {
		t.Errorf("Retry() = (%v, %v), want (0, true)", retry, ok)
	}
}

// The field production in §9.2.5 ends in CR, LF or CRLF. A blank line is
// needed only to dispatch an event.
func TestSpec_RetryAtEOF(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  time.Duration
		set   bool
	}{
		{"retry: 2500", 0, false},
		{"retry: 1000\nretry: 2", time.Second, true},
		{"retry: 2500\n", 2500 * time.Millisecond, true},
		{"retry: 2500\r", 2500 * time.Millisecond, true},
		{"retry: 2500\r\n", 2500 * time.Millisecond, true},
	} {
		r := NewReader(strings.NewReader(tc.input))
		if msgs, err := collectMessages(r); err != nil || len(msgs) != 0 {
			t.Fatalf("%q yielded %s, %v, want no messages", tc.input, describe(msgs), err)
		}
		if d, ok := r.Retry(); d != tc.want || ok != tc.set {
			t.Errorf("%q: Retry() = (%v, %t), want (%v, %t)", tc.input, d, ok, tc.want, tc.set)
		}
	}
}

func TestSpec_EventTypeClearedBetweenEvents(t *testing.T) {
	msgs := requireMessages(t, "event: update\ndata: first\n\ndata: second\n\nevent: ignored\n\ndata: third\n\n", 3)
	if msgs[0].Event != "update" {
		t.Errorf("msgs[0].Event = %q, want %q", msgs[0].Event, "update")
	}
	if msgs[1].Event != defaultEvent {
		t.Errorf("msgs[1].Event = %q, want %q (event type must reset between events)", msgs[1].Event, defaultEvent)
	}
	if msgs[2].Event != defaultEvent {
		t.Errorf("msgs[2].Event = %q, want %q (a block without data must not leave its type)", msgs[2].Event, defaultEvent)
	}
}

func TestSpec_EventTypeOverwrittenWithinEvent(t *testing.T) {
	msgs := requireMessages(t, "event: first\nevent: second\ndata: x\n\n", 1)
	if msgs[0].Event != "second" {
		t.Errorf("Event = %q, want %q", msgs[0].Event, "second")
	}
}

func TestSpec_EmptyEventFieldRestoresDefault(t *testing.T) {
	msgs := requireMessages(t, "event: custom\nevent:\ndata: x\n\n", 1)
	if msgs[0].Event != defaultEvent {
		t.Errorf("Event = %q, want %q", msgs[0].Event, defaultEvent)
	}
}

func TestSpec_FieldOrderDoesNotAffectDispatch(t *testing.T) {
	msgs := requireMessages(t, "data: x\nevent: custom\nid: 7\n\n", 1)
	if got := msgs[0]; got.ID != "7" || got.Event != "custom" || string(got.Data) != "x" {
		t.Errorf("got %s, want ID 7, event custom, data x", describe(msgs))
	}
}

func TestSpec_MixedLineEndings(t *testing.T) {
	in := "data: a\n\ndata: b\r\n\r\ndata: c\r\r"
	msgs := requireMessages(t, in, 3)
	for i, want := range []string{"a", "b", "c"} {
		if got := string(msgs[i].Data); got != want {
			t.Errorf("msgs[%d].Data = %q, want %q", i, got, want)
		}
	}
}

func TestSpec_BOMOnlyStrippedAtStart(t *testing.T) {
	in := "\uFEFFdata: a\uFEFFb\n\n"
	msgs := requireMessages(t, in, 1)
	if got := string(msgs[0].Data); got != "a\uFEFFb" {
		t.Errorf("data = %q, want %q (interior BOM must be preserved)", got, "a\uFEFFb")
	}
}

// TestSpec_DoubleBOMStripsOnlyOne mirrors WPT format-bom-2.any.js. The second
// BOM becomes part of the first field name, so that data field is ignored.
func TestSpec_DoubleBOMStripsOnlyOne(t *testing.T) {
	in := "\uFEFF\uFEFFdata: first\n\ndata: second\n\ndata: trailing"
	msgs := requireMessages(t, in, 1)
	if string(msgs[0].Data) != "second" {
		t.Errorf("got %s, want only the second event", describe(msgs))
	}
}

// TestSpec_WPTFieldParsing ports the Web Platform Tests field-parsing vector.
// It covers NULL data, literal/case-sensitive field names, mixed line endings,
// the first-colon split, the single-space rule, and empty data fields together.
func TestSpec_WPTFieldParsing(t *testing.T) {
	in := "data:\x00\n" +
		"data:  2\r" +
		"Data:1\n" +
		"data\x00:2\n" +
		"data:1\r" +
		"\x00data:4\n" +
		"da-ta:3\r" +
		"data_5\n" +
		"data:3\r" +
		"data:\r\n" +
		" data:32\n" +
		"data:4\n\n"
	msgs := requireMessages(t, in, 1)
	if got, want := string(msgs[0].Data), "\x00\n 2\n1\n3\n\n4"; got != want {
		t.Errorf("data = %q, want %q", got, want)
	}
}

// Streams are decoded using the Encoding Standard's UTF-8 decoder, whose
// replacement mode emits one U+FFFD for this malformed subsequence before
// reprocessing the following ASCII byte.
func TestSpec_MalformedUTF8UsesReplacementDecoder(t *testing.T) {
	msgs := requireMessages(t, "data: \xe1\x80A\n\n", 1)
	if string(msgs[0].Data) != "�A" {
		t.Errorf("data = %q, want %q", msgs[0].Data, "�A")
	}
}

func TestSpec_StreamOfOnlyComments(t *testing.T) {
	requireMessages(t, ": one\n: two\n: three\n\n", 0)
}

func TestSpec_EmptyStream(t *testing.T) {
	requireMessages(t, "", 0)
}

func TestSpec_StreamOfOnlyBOM(t *testing.T) {
	requireMessages(t, "\uFEFF", 0)
}

func TestSpec_UTF8MultiByteData(t *testing.T) {
	const payload = "你好，世界 — αβγ — 🚀"
	msgs := requireMessages(t, "data: "+payload+"\n\n", 1)
	if got := string(msgs[0].Data); got != payload {
		t.Errorf("data = %q, want %q", got, payload)
	}
}

// TestSpec_Example_StockTicker reproduces the canonical stock-ticker example
// from §9.2.6.
func TestSpec_Example_StockTicker(t *testing.T) {
	msgs := requireMessages(t, "data: YHOO\ndata: +2\ndata: 10\n\n", 1)
	const want = "YHOO\n+2\n10"
	if got := string(msgs[0].Data); got != want {
		t.Errorf("data = %q, want %q", got, want)
	}
	if msgs[0].Event != "message" {
		t.Errorf("event = %q, want %q (default)", msgs[0].Event, "message")
	}
}

// TestSpec_Example_FourBlocks reproduces the four-block example from §9.2.6
// exercising comments, id propagation, id reset by empty value, and the
// single-leading-space rule.
func TestSpec_Example_FourBlocks(t *testing.T) {
	in := ": test stream\n\n" +
		"data: first event\nid: 1\n\n" +
		"data:second event\nid\n\n" +
		"data:  third event\n\n"

	msgs := requireMessages(t, in, 3)

	want := []ReceivedMessage{
		{ID: "1", Event: "message", Data: []byte("first event")},
		{ID: "", Event: "message", Data: []byte("second event")},
		{ID: "", Event: "message", Data: []byte(" third event")}, // one space preserved
	}
	for i, w := range want {
		if msgs[i].ID != w.ID {
			t.Errorf("msgs[%d].ID = %q, want %q", i, msgs[i].ID, w.ID)
		}
		if msgs[i].Event != w.Event {
			t.Errorf("msgs[%d].Event = %q, want %q", i, msgs[i].Event, w.Event)
		}
		if string(msgs[i].Data) != string(w.Data) {
			t.Errorf("msgs[%d].Data = %q, want %q", i, msgs[i].Data, w.Data)
		}
	}
}

// TestSpec_Example_DataOnlyVariations reproduces the empty-data example from
// §9.2.6: the first block fires an empty-string event, the middle block fires a
// single-newline event, and the last block is discarded (no blank line).
func TestSpec_Example_DataOnlyVariations(t *testing.T) {
	in := "data\n\ndata\ndata\n\ndata:\n"
	msgs := requireMessages(t, in, 2)
	if got := string(msgs[0].Data); got != "" {
		t.Errorf("msgs[0].Data = %q, want empty string", got)
	}
	if got := string(msgs[1].Data); got != "\n" {
		t.Errorf("msgs[1].Data = %q, want %q", got, "\n")
	}
}

// TestSpec_Example_ColonSpaceEquivalence reproduces the final §9.2.6 example:
// "data:test" and "data: test" fire identical events.
func TestSpec_Example_ColonSpaceEquivalence(t *testing.T) {
	msgs := requireMessages(t, "data:test\n\ndata: test\n\n", 2)
	if string(msgs[0].Data) != string(msgs[1].Data) {
		t.Errorf("msgs[0] = %q, msgs[1] = %q (must be identical)", msgs[0].Data, msgs[1].Data)
	}
	if got := string(msgs[0].Data); got != "test" {
		t.Errorf("data = %q, want %q", got, "test")
	}
}

func TestSpec_WriterRejectsCRLFInIDAndEvent(t *testing.T) {
	cases := []struct {
		name string
		msg  Message
	}{
		{"id_LF", Message{ID: eventID("1\n2"), Data: []byte("x")}},
		{"id_CR", Message{ID: eventID("1\r2"), Data: []byte("x")}},
		{"id_CRLF", Message{ID: eventID("1\r\n2"), Data: []byte("x")}},
		{"event_LF", Message{Event: "ev\nent", Data: []byte("x")}},
		{"event_CR", Message{Event: "ev\rent", Data: []byte("x")}},
		{"event_CRLF", Message{Event: "ev\r\nent", Data: []byte("x")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter(&strings.Builder{})
			if err := w.Write(tc.msg); err == nil {
				t.Error("Write() succeeded, want error")
			}
		})
	}
}

func TestSpec_WriterCommentSyntax(t *testing.T) {
	cases := []struct{ name, comment, want string }{
		{"empty", "", ":\n"},
		{"text", "ping", ": ping\n"},
		{"multiline", "a\nb", ": a\n: b\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderComment(t, tc.comment); got != tc.want {
				t.Errorf("WriteComment(%q) sent %q, want %q", tc.comment, got, tc.want)
			}
		})
	}
}

func TestSpec_WriterRejectsNULLInID(t *testing.T) {
	w := NewWriter(&strings.Builder{})
	if err := w.Write(Message{ID: eventID("bad\x00id"), Data: []byte("hello")}); err == nil {
		t.Error("Write() with NUL in the ID succeeded, want error")
	}
}

func TestSpec_WriterDataMultilineRoundTrip(t *testing.T) {
	cases := []struct{ name, data string }{
		{"LF", "a\nb\nc"},
		{"CRLF", "a\r\nb\r\nc"},
		{"CR", "a\rb\rc"},
		{"mixed", "a\nb\r\nc\rd"},
		{"trailing_LF", "a\nb\n"},
		{"trailing_CRLF", "a\r\nb\r\n"},
		{"trailing_CR", "a\rb\r"},
		{"empty_interior_line", "a\n\nb"},
	}

	normalise := func(s string) string {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
		return s
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wire := writeMessage(t, Message{Data: []byte(tc.data)})
			msgs := requireMessages(t, wire, 1)
			got, want := string(msgs[0].Data), normalise(tc.data)
			if got != want {
				t.Errorf("data round-trip: got %q, want %q (normalised from %q)", got, want, tc.data)
			}
		})
	}
}

func TestSpec_WriterFrameTerminatedByBlankLine(t *testing.T) {
	got := writeMessage(t, Message{Data: []byte("x")})
	if !strings.HasSuffix(got, "\n\n") {
		t.Errorf("Write() sent %q, want a frame ending in a blank line", got)
	}
}

func TestSpec_TrailingDataNoBlankLineDiscarded(t *testing.T) {
	cases := []struct{ name, in string }{
		{"data", "data: hello"},
		{"data_with_LF", "data: hello\n"},
		{"all_fields", "id: 1\nevent: x\ndata: y"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireMessages(t, tc.in, 0)
		})
	}
}

func TestSpec_LastEventIDPersistsAfterIncompleteEvent(t *testing.T) {
	in := "id: 1\ndata: first\n\nid: 2\ndata: orphan"

	r := NewReader(strings.NewReader(in))
	msgs, err := collectMessages(r)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("got %s, %v, want 1 message", describe(msgs), err)
	}
	if msgs[0].ID != "1" || r.LastEventID() != "1" {
		t.Errorf("dispatched ID %q, last ID %q, want %q for both", msgs[0].ID, r.LastEventID(), "1")
	}
}
