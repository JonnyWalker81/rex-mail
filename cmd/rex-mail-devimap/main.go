// Command rex-mail-devimap serves made-up mail over IMAP on the loopback
// interface, for development. With -smtp it also takes mail there, prints what
// it gets and delivers none of it. It keeps nothing: every start is freshly
// seeded. It exits when its parent does.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"rex-mail/internal/devimap"
	"rex-mail/internal/devsmtp"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:0", "loopback address to serve on")
	config := flag.String("config", "", "write a config file for this server to this path")
	smtp := flag.String("smtp", "", "loopback address to take mail on over SMTP, such as 127.0.0.1:0")
	smtpCA := flag.String("smtp-ca", "", "write the SMTP server's certificate to this path")
	far := flag.Int("far", 0, "serve this many accounts like a busy provider far away instead, the first with 50000 messages")
	flag.Parse()
	serve := func() error { return run(*listen, *config, *smtp, *smtpCA) }
	switch {
	case *far > 0 && *smtp != "":
		serve = func() error { return errors.New("the accounts of -far cannot send, so it takes no -smtp") }
	case *far > 0:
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

func run(listen, config, smtp, smtpCA string) error {
	server, err := devimap.Start(listen)
	if err != nil {
		return err
	}
	defer server.Close()
	if smtp != "" {
		sink, err := devsmtp.New(smtp, devsmtp.Options{Received: func(m devsmtp.Message) error {
			fmt.Printf("received from %s for %s:\n%s\n", m.From, strings.Join(m.To, ", "), m.Data)
			return nil
		}})
		if err != nil {
			return err
		}
		defer sink.Close()
		server.SMTPPort = sink.Port()
		if smtpCA != "" {
			if err := os.WriteFile(smtpCA, sink.CertPEM(), 0o600); err != nil {
				return err
			}
		}
		fmt.Printf("taking mail on 127.0.0.1:%d\n", sink.Port())
	}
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
