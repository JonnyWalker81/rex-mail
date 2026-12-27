package mail

import "context"

type progressKey struct{}

// WithProgress has the Backend calls made with the context tell what they are
// waiting for, in words that follow "waiting for", such as "imap.example.org to
// list the folders". tell must not block.
func WithProgress(ctx context.Context, tell func(string)) context.Context {
	return context.WithValue(ctx, progressKey{}, tell)
}

// Progress tells whoever asked with WithProgress what a call is waiting for.
func Progress(ctx context.Context, what string) {
	if tell, ok := ctx.Value(progressKey{}).(func(string)); ok {
		tell(what)
	}
}
