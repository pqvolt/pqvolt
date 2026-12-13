package git

import (
	"errors"
	"fmt"
	"strings"
)

// ErrOptionArg: a revision, ref, URL or path that starts with '-' would be
// read by git as an option (Aikido A7, review rc1 L18).
var ErrOptionArg = errors.New("argument starts with '-'")

// notOption refuses a value that git would read as an option. Every git
// call that takes a revision, URL or path from outside its own output
// checks it (paths also go after "--"). The error never repeats the value.
func notOption(what string, vals ...string) error {
	for _, v := range vals {
		if strings.HasPrefix(v, "-") {
			return fmt.Errorf("%w: refusing a %s that git would read as an option", ErrOptionArg, what)
		}
	}
	return nil
}
