//go:build pkcs11 && !tpm_static

package pkcs11

import (
	"errors"
	"testing"

	"github.com/iluxav/nvolt/internal/hsmtest"
)

// L22 on SoftHSM (opt-in through NVOLT_TEST_PKCS11_MODULE; skipped when
// SoftHSM is not installed): a token that is initialized but has no user PIN
// is refused, never passed to C_InitToken with the user PIN as the SO PIN.
func TestSoftHSMEnsureTokenInitializedRefusesInitializedToken(t *testing.T) {
	mod := hsmtest.ProvisionBlank(t)
	m, err := Open(mod)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	if err := m.initialize(); err != nil {
		t.Fatal(err)
	}
	slot, _, err := m.findSlot(hsmtest.TokenLabel)
	if err != nil {
		t.Fatal(err)
	}
	// Re-initialize with the real SO PIN: initialized, user PIN cleared.
	if err := m.initToken(slot, hsmtest.TokenLabel, hsmtest.SOPIN); err != nil {
		t.Fatal(err)
	}
	_, flags, err := m.findSlot(hsmtest.TokenLabel)
	if err != nil {
		t.Fatal(err)
	}
	if flags&CKF_TOKEN_INITIALIZED == 0 || flags&CKF_USER_PIN_INITIALIZED != 0 {
		t.Fatalf("setup: flags %#x, want initialized without user PIN", flags)
	}
	// The user PIN differs from the SO PIN here: before the fix this spent an
	// SO-PIN try on a guess.
	called := false
	inited, err := m.EnsureTokenInitialized(hsmtest.TokenLabel, hsmtest.PIN, func() { called = true })
	if inited || called || !errors.Is(err, ErrTokenAlreadyInitialized) {
		t.Fatalf("EnsureTokenInitialized = (%v, %v), onInit called %v; want a refusal wrapping ErrTokenAlreadyInitialized", inited, err, called)
	}
}
