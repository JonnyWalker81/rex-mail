package imap

import "time"

// Hurry shortens the waits of b's watches.
func Hurry(b *Backend, reissue, command time.Duration) {
	b.timing = timing{
		settle:  100 * time.Millisecond,
		reissue: reissue,
		poll:    50 * time.Millisecond,
		retry:   20 * time.Millisecond,
		maximum: 200 * time.Millisecond,
		command: command,
	}
}
