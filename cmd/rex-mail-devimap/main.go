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
	accounts := flag.String("accounts", "", "write an accounts file for this server to this path")
	flag.Parse()
	if err := run(*listen, *accounts); err != nil {
		fmt.Fprintln(os.Stderr, "rex-mail-devimap:", err)
		os.Exit(1)
	}
}

func run(listen, accounts string) error {
	parent := os.Getppid()
	server, err := devimap.Start(listen)
	if err != nil {
		return err
	}
	defer server.Close()
	if accounts != "" {
		// The rename makes the file appear whole to whoever waits for it.
		if err := os.WriteFile(accounts+".new", []byte(server.Accounts()), 0o600); err != nil {
			return err
		}
		if err := os.Rename(accounts+".new", accounts); err != nil {
			return err
		}
	}
	fmt.Println("serving on", server.Addr())
	for os.Getppid() == parent {
		time.Sleep(time.Second)
	}
	return nil
}
