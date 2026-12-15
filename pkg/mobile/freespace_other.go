//go:build !unix

package mobile

import "errors"

// volumeFree is unknown off unix (the apps run on iOS and Android only; the
// package still builds for the CLI's tests on Windows).
func volumeFree(string) (int64, error) {
	return 0, errors.New("free space unknown on this platform")
}
