package main

import (
	"errors"
	"syscall"
	"time"
)

// The editor's split holds the write end of a pipe for as long as it lives, so
// that the plugin reads the end of the pipe when the editor is done, however it
// ended: by quitting, or with its split closed or its process killed. Nothing
// is polled.
//
// $1 is the draft and $2 the pipe, and what follows is the editor. Without one
// it is VISUAL or EDITOR of a login shell, or else vi. Rex starts programs with
// a bare PATH, so the editor is looked for on the login shell's: what env
// prints there reads the same whatever the shell is.
const editorShell = `f=$1; p=$2; shift 2
[ -p "$p" ] || exit 0
exec 3>"$p"
shell=${SHELL:-}
[ -x "$shell" ] || shell=/bin/zsh
[ -x "$shell" ] || shell=/bin/sh
# The login shell's environment goes to a file, without the pipe and for at most
# five seconds, so that a profile that leaves a program running, or never ends,
# holds up neither the editor nor the end of the pipe.
umask 077
seen=${p%/*}/login.env
"$shell" -l -c /usr/bin/env </dev/null >"$seen" 2>/dev/null 3>&- &
asked=$!
( sleep 5; kill "$asked" ) </dev/null >/dev/null 2>&1 3>&- &
watch=$!
wait "$asked" 2>/dev/null
kill "$watch" 2>/dev/null
login=$(cat "$seen" 2>/dev/null)
rm -f "$seen"
var() { printf '%s\n' "$login" | sed -n "s/^$1=//p" | tail -n 1; }
if [ $# -eq 0 ]; then
	e=$(var VISUAL)
	[ -n "$e" ] || e=$(var EDITOR)
	set -- /bin/sh -c "${e:-vi} \"\$@\"" editor
fi
found=$(var PATH)
[ -z "$found" ] || PATH=$found:$PATH
export PATH
"$@" "$f" 3>&-
# Something is left to do, so that no shell replaces itself with the editor and
# closes the pipe by doing so.
exit 0`

// awaitEditor returns once the editor that writes to pipe is done. A pipe that
// was just made is waited for until its editor opens it. One of an earlier run
// of the plugin is not: with no editor on it, the editor is done.
func awaitEditor(pipe string, fresh bool) error {
	flags := syscall.O_RDONLY | syscall.O_CLOEXEC
	if !fresh {
		flags |= syscall.O_NONBLOCK
	}
	fd, err := syscall.Open(pipe, flags, 0)
	// The runtime's own signals interrupt a wait.
	for errors.Is(err, syscall.EINTR) {
		fd, err = syscall.Open(pipe, flags, 0)
	}
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := syscall.SetNonblock(fd, false); err != nil {
		return err
	}
	var buf [64]byte
	for {
		n, err := syscall.Read(fd, buf[:])
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if n <= 0 {
			return err
		}
	}
}

// releaseEditor ends an awaitEditor whose editor never came.
func releaseEditor(pipe string) {
	for range 100 {
		fd, err := syscall.Open(pipe, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err == nil {
			syscall.Close(fd)
			return
		}
		// ENXIO: nobody reads yet.
		if !errors.Is(err, syscall.ENXIO) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
