// Command rex-mail-devimap serves made-up mail over IMAP on the loopback
// interface, for development. With -smtp it also takes mail there, prints what
// it gets and delivers none of it. It keeps nothing: every start is freshly
// seeded. It exits when its parent does.
package main

import (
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
	flag.Parse()
	if err := run(*listen, *config, *smtp, *smtpCA); err != nil {
		fmt.Fprintln(os.Stderr, "rex-mail-devimap:", err)
		os.Exit(1)
	}
}

func run(listen, config, smtp, smtpCA string) error {
	parent := os.Getppid()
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
	for os.Getppid() == parent {
		time.Sleep(time.Second)
	}
	return nil
}
