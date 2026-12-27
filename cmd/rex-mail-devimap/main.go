// Command rex-mail-devimap serves made-up mail over IMAP on the loopback
// interface, for development. It keeps nothing: every start is freshly seeded.
// It exits when its parent does.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"rex-mail/internal/devimap"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:0", "loopback address to serve on")
	config := flag.String("config", "", "write a config file for this server to this path")
	far := flag.Int("far", 0, "serve this many accounts like a busy provider far away instead, the first with 50000 messages")
	flag.Parse()
	serve := func() error { return run(*listen, *config) }
	if *far > 0 {
		serve = func() error { return runFar(*far, *config) }
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, "rex-mail-devimap:", err)
		os.Exit(1)
	}
}

func runFar(accounts int, config string) error {
	servers, err := devimap.StartProviders(accounts, devimap.Provider)
	for _, s := range servers {
		defer s.Close()
	}
	if err != nil {
		return err
	}
	if err := os.WriteFile(config, []byte(devimap.FarConfig(servers)), 0o600); err != nil {
		return err
	}
	fmt.Println("serving", accounts, "accounts")
	waitForParent()
	return nil
}

func run(listen, config string) error {
	server, err := devimap.Start(listen)
	if err != nil {
		return err
	}
	defer server.Close()
	if config != "" {
		if err := server.WriteConfig(config); err != nil {
			return err
		}
	}
	fmt.Println("serving on", server.Addr())
	waitForParent()
	return nil
}

func waitForParent() {
	for parent := os.Getppid(); os.Getppid() == parent; {
		time.Sleep(time.Second)
	}
}
