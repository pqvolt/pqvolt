package cli

import (
	"strings"
	"testing"
)

// Aikido A8: a machine ID typed for grant, vouch or upgrade is checked
// before it names a file under machines/ (sc is never reached).
func TestVerifiedMachineFileRefusesPathIDs(t *testing.T) {
	for _, id := range []string{"", "..", "../x", "a/b", `a\b`, "a:b", "con", "m\n"} {
		_, err := verifiedMachineFile(nil, id)
		if err == nil || !strings.Contains(err.Error(), "invalid machine") {
			t.Errorf("id %q: err = %v", id, err)
		}
	}
}
