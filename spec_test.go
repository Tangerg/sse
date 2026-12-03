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
	if err != nil || len(msgs) != 1 {
		t.Fatalf("got %v, %v", msgs, err)
	}
	msg := msgs[0]
	if msg.ID != "" || msg.Event != "message" || string(msg.Data) != "probe" {
		t.Errorf("case-mismatched field changed event to %q", msg)
	}
	if d, ok := r.Retry(); ok {
		t.Errorf("case-mismatched retry set delay to %v", d)
	}
}

func TestSpec_UnknownFieldIgnored(t *testing.T) {
	msgs := requireMessages(t, "foo: bar\nbaz: qux\ndata: hello\n\n", 1)
	if string(msgs[0].Data) != "hello" {
		t.Errorf("got %v, want one message with data=hello", msgs)
	}
}

func TestSpec_SingleLeadingSpace(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no space", "data:test\n\n", "test"},
		{"one space", "data: test\n\n", "test"},
		{"two spaces — one preserved", "data:  test\n\n", " test"},
		{"three spaces — two preserved", "data:   test\n\n", "  test"},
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
		t.Errorf("got %v, want one message with ID=second", msgs)
	}
}

func TestSpec_RetryRequiresOnlyDigits(t *testing.T) {
	cases := []struct{ name, line string }{
		{"empty value", "retry: \n"},
		{"empty value no space", "retry:\n"},
		{"negative", "retry: -100\n"},
		{"plus sign", "retry: +100\n"},
		{"trailing letter", "retry: 100ms\n"},
		{"leading letter", "retry: a100\n"},
		{"fractional", "retry: 1.5\n"},
		{"hex", "retry: 0xff\n"},
		// Overflowing digits followed by a non-digit: must be ignored for the
		// non-digit, not clamped as an overflowing integer.
		{"overflow then non-digit suffix", "retry: 999999999999999999999999x\n"},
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
			t.Fatalf("%q yielded %v, %v", tc.input, msgs, err)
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
		t.Errorf("control-only block changed next type to %q", msgs[2].Event)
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
		t.Errorf("got %v, want one default message event", msgs)
	}
}

func TestSpec_FieldOrderDoesNotAffectDispatch(t *testing.T) {
	msgs := requireMessages(t, "data: x\nevent: custom\nid: 7\n\n", 1)
	if got := msgs[0]; got.ID != "7" || got.Event != "custom" || string(got.Data) != "x" {
		t.Errorf("message = %+v, want ID=7 Event=custom Data=x", got)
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
		t.Errorf("got %v, want only the second event", msgs)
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
		t.Errorf("got %v, want one message with data=%q", msgs, "�A")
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

	want := []Message{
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
		{"id with LF", Message{ID: "1\n2", Data: []byte("x")}},
		{"id with CR", Message{ID: "1\r2", Data: []byte("x")}},
		{"id with CRLF", Message{ID: "1\r\n2", Data: []byte("x")}},
		{"event with LF", Message{Event: "ev\nent", Data: []byte("x")}},
		{"event with CR", Message{Event: "ev\rent", Data: []byte("x")}},
		{"event with CRLF", Message{Event: "ev\r\nent", Data: []byte("x")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter(&strings.Builder{})
			if err := w.Write(tc.msg); err == nil {
				t.Errorf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestSpec_WriterCommentSyntax(t *testing.T) {
	cases := []struct{ name, comment, want string }{
		{"empty", "", ":\n"},
		{"non-empty", "ping", ": ping\n"},
		{"multi-line split", "a\nb", ": a\n: b\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderComment(t, tc.comment); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSpec_WriterRejectsNULLInID(t *testing.T) {
	w := NewWriter(&strings.Builder{})
	if err := w.Write(Message{ID: "bad\x00id", Data: []byte("hello")}); err == nil {
		t.Error("expected error for NULL-containing id, got nil")
	}
}

func TestSpec_WriterDataMultilineRoundTrip(t *testing.T) {
	cases := []struct{ name, data string }{
		{"LF only", "a\nb\nc"},
		{"CRLF only", "a\r\nb\r\nc"},
		{"CR only", "a\rb\rc"},
		{"mixed", "a\nb\r\nc\rd"},
		{"trailing LF", "a\nb\n"},
		{"trailing CRLF", "a\r\nb\r\n"},
		{"trailing CR", "a\rb\r"},
		{"empty interior line", "a\n\nb"},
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
		t.Errorf("frame must end with blank line: %q", got)
	}
}

func TestSpec_TrailingDataNoBlankLineDiscarded(t *testing.T) {
	cases := []struct{ name, in string }{
		{"data only", "data: hello"},
		{"data with LF but no blank line", "data: hello\n"},
		{"id+event+data without blank line", "id: 1\nevent: x\ndata: y"},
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
		t.Fatalf("got %v, %v", msgs, err)
	}
	if msgs[0].ID != "1" || r.LastEventID() != "1" {
		t.Errorf("dispatched ID = %q, final ID = %q", msgs[0].ID, r.LastEventID())
	}
}
