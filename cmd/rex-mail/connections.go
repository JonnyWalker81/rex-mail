package main

import (
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"

	"rex-mail/internal/config"
	"rex-mail/internal/mail"
	"rex-mail/internal/mail/imap"
)

// connections holds one mail.Backend for each account that a block has shown,
// for the blocks to share.
type connections struct {
	mu   sync.Mutex
	open map[accountKey]*connection

	inboxes inboxes
	outbox  outbox
}

type accountKey struct{ file, name string }

type connection struct {
	account     config.Account
	fingerprint string
	backend     mail.Backend
	// superseded says that the file has since described the account otherwise,
	// or not at all. backend is closed then.
	superseded atomic.Bool

	known known

	hearing sync.Mutex
	watches map[string]*folderWatch // by folder
	slots   chan struct{}           // holds a token for each of them that is connected
}

// folderWatches is how many folders of one account can be watched at once. With
// the main connection, the one that counts and the one on the inbox, that keeps
// an account to 8 connections. Gmail allows 15, for all of a user's devices.
const folderWatches = 5

// fingerprint is equal for two accounts that are set up alike.
func fingerprint(account config.Account) string {
	data, err := json.Marshal(account)
	if err != nil {
		panic(err) // an Account is plain data
	}
	return string(data)
}

// to returns the connection for account i of those that file now describes,
// and closes the connections that no longer match the file.
func (c *connections) to(file string, accounts []config.Account, i int) *connection {
	var outdated []*connection
	c.mu.Lock()
	for key, open := range c.open {
		if key.file == file && !slices.ContainsFunc(accounts, func(a config.Account) bool { return fingerprint(a) == open.fingerprint }) {
			outdated = append(outdated, open)
			delete(c.open, key)
		}
	}
	key := accountKey{file, accounts[i].Name}
	found := c.open[key]
	if found == nil {
		backend := imap.New(accounts[i], nil)
		backend.SeparateCounts()
		found = &connection{account: accounts[i], fingerprint: fingerprint(accounts[i]), backend: backend, slots: make(chan struct{}, folderWatches)}
		if c.open == nil {
			c.open = map[accountKey]*connection{}
		}
		c.open[key] = found
	}
	c.mu.Unlock()
	for _, old := range outdated {
		old.superseded.Store(true)
		old.backend.Close()
	}
	return found
}
