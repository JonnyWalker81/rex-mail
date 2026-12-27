package imap

import "time"

// Hurry shortens the waits of b's watches. answer is how long the server gets
// to show that it is there.
func Hurry(b *Backend, reissue, answer time.Duration) {
	b.timing = timing{
		settle:  100 * time.Millisecond,
		reissue: reissue,
		refresh: time.Hour,
		probe:   answer,
		poll:    50 * time.Millisecond,
		retry:   20 * time.Millisecond,
		maximum: 200 * time.Millisecond,
		command: time.Minute,
	}
}
