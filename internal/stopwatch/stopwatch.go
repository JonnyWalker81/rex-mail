// Package stopwatch writes to stderr how long each stage of a load takes, when the
// environment variable REXMAIL_TIMINGS is set. The lines name accounts and
// folders, and hold nothing of a message.
package stopwatch

import (
	"fmt"
	"log"
	"os"
	"time"
)

var out = func() *log.Logger {
	if os.Getenv("REXMAIL_TIMINGS") == "" {
		return nil
	}
	return log.New(os.Stderr, "", 0)
}()

// Start starts a stage, and the function it returns ends it.
func Start(format string, args ...any) (end func()) {
	if out == nil {
		return func() {}
	}
	name, began := fmt.Sprintf(format, args...), time.Now()
	return func() {
		took := time.Since(began)
		out.Printf("timing %s %7.1f ms  %s", began.Format("15:04:05.000"), took.Seconds()*1000, name)
	}
}
