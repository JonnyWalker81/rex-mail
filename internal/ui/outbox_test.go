package ui

import (
	"strings"
	"testing"

	"rex-mail/internal/mail"
	"rex-mail/internal/term"
)

func TestTheOutboxListClosesWhenItEmpties(t *testing.T) {
	queued := Outbox{Items: []Outgoing{{ID: "a", State: OutgoingQueued, Subject: "Lunch", To: []mail.Address{{Email: "ada@example.org"}}}}}
	m, _ := apply(loaded(wide), queued, key('O'))
	if !strings.Contains(screen(m), "┌─ Outbox") {
		t.Fatalf("no list\n%s", screen(m))
	}
	m, _ = apply(m, Outbox{})
	if strings.Contains(screen(m), "Outbox") {
		t.Errorf("the list stays\n%s", screen(m))
	}
}

func TestAShortenedAddressKeepsTheEndOfItsDomain(t *testing.T) {
	for _, c := range []struct {
		email string
		width int
		want  string
	}{
		{"ada@example.org", 15, "ada@example.org"},
		{"accounts.payable@bank.example", 20, "accoun…@bank.example"},
		{"help@bank.example.org.evil.example", 20, "…le.org.evil.example"},
	} {
		if got := ShortAddress(c.email, c.width); got != c.want || term.Width(got) > c.width {
			t.Errorf("%s in %d is %q, want %q", c.email, c.width, got, c.want)
		}
	}
}
