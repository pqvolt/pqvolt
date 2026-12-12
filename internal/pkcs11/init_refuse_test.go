package pkcs11

import (
	"errors"
	"testing"
)

func TestRefuseInitOfInitializedToken(t *testing.T) {
	cases := []struct {
		name       string
		flags      uintptr
		sealedWolf bool
		refuse     bool
	}{
		{"blank token", 0, false, false},
		{"initialized, no user PIN", CKF_TOKEN_INITIALIZED, false, true},
		{"initialized, no user PIN, built-in module", CKF_TOKEN_INITIALIZED, true, false},
		{"user PIN set without init flag", CKF_USER_PIN_INITIALIZED, false, false},
	}
	for _, c := range cases {
		err := refuseInitOfInitializedToken(c.flags, c.sealedWolf)
		if (err != nil) != c.refuse {
			t.Errorf("%s: err = %v, refuse = %v", c.name, err, c.refuse)
		}
		if err != nil && !errors.Is(err, ErrTokenAlreadyInitialized) {
			t.Errorf("%s: err does not wrap ErrTokenAlreadyInitialized", c.name)
		}
	}
}
