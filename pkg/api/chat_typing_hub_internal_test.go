package api

import "testing"

func TestTypingEventsAreQueuedOnlyForReadersAndNeverCostAStream(t *testing.T) {
	t.Parallel()
	h := newHub()
	reader, err := h.subscribe("reader", "", "", "", overviewNone)
	if err != nil {
		t.Fatal(err)
	}
	reader.setReadableChannels(map[string]bool{"mine": true})
	typer, err := h.subscribe("typer", "", "", "", overviewNone)
	if err != nil {
		t.Fatal(err)
	}
	typer.setReadableChannels(map[string]bool{"mine": true})

	h.publishChat(chatEvent{Type: eventTyping, ChannelID: "elsewhere", UserID: "typer"})
	if got := len(reader.events); got != 0 {
		t.Fatalf("a typing event of a channel the reader cannot read was queued (%d)", got)
	}
	h.publishChat(chatEvent{Type: eventTyping, ChannelID: "mine", UserID: "typer"})
	if got, own := len(reader.events), len(typer.events); got != 1 || own != 0 {
		t.Fatalf("reader has %d, typer %d queued events, want 1 and 0", got, own)
	}

	// A flood fills no more than half of the buffer and does not drop the stream.
	for range 10 * subscriberBuffer {
		h.publishChat(chatEvent{Type: eventTyping, ChannelID: "mine", UserID: "typer"})
	}
	select {
	case <-reader.done:
		t.Fatal("typing events dropped the stream")
	default:
	}
	if got := len(reader.events); got > subscriberBuffer/2 {
		t.Errorf("%d typing events queued, want at most %d", got, subscriberBuffer/2)
	}
	// Room is left for the events that matter.
	for range subscriberBuffer / 2 {
		h.publishChat(chatEvent{Type: eventMessageCreated, ChannelID: "mine"})
	}
	select {
	case <-reader.done:
		t.Fatal("messages did not fit next to the typing events")
	default:
	}
}
