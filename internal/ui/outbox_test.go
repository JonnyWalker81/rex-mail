package ui

import (
	"strings"
	"testing"
)

func TestTheOutboxListClosesWhenItEmpties(t *testing.T) {
	queued := Outbox{Items: []Outgoing{{ID: "a", State: OutgoingQueued, Subject: "Lunch", To: "ada@example.org"}}}
	m, _ := apply(loaded(wide), queued, key('O'))
	if !strings.Contains(screen(m), "┌─ Outbox") {
		t.Fatalf("no list\n%s", screen(m))
	}
	m, _ = apply(m, Outbox{})
	if strings.Contains(screen(m), "Outbox") {
		t.Errorf("the list stays\n%s", screen(m))
	}
}
