// Command rex-mail is a Rex block plugin. Rex starts it itself; see
// scripts/dev-server.sh for an isolated server that does so.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "rex-mail: not implemented yet")
	os.Exit(1)
}
