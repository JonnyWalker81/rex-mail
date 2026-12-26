//go:build !windows

package config

import "testing"

// PretendToBe makes the files of the user who runs the tests another user's.
func PretendToBe(t *testing.T, uid int) {
	old := userID
	userID = func() int { return uid }
	t.Cleanup(func() { userID = old })
}
