package main

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestAC2MessageIDFromUpdatesMatchesPersistedRandomID(t *testing.T) {
	result := &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateMessageID{RandomID: 8, ID: 80},
		&tg.UpdateMessageID{RandomID: 7, ID: 70},
	}}
	id, ok := messageIDFromUpdates(result, 7)
	if !ok || id != 70 {
		t.Fatalf("got id=%d ok=%t", id, ok)
	}
	if id, ok := messageIDFromUpdates(result, 9); ok || id != 0 {
		t.Fatalf("accepted unrelated mapping: id=%d ok=%t", id, ok)
	}
}

func TestMessageIDFromShortSentResponse(t *testing.T) {
	id, ok := messageIDFromUpdates(&tg.UpdateShortSentMessage{ID: 123}, 7)
	if !ok || id != 123 {
		t.Fatalf("got id=%d ok=%t", id, ok)
	}
}
