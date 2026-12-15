//go:build linux && pkcs11 && !tpm_static

package pkcs11

// R-L22 / A18 verification on swtpm: the C_InitToken exemption of the built-in
// sealed wolfPKCS11 module, on a fresh token store and a fresh swtpm state
// (scripts/swtpm-test.sh starts swtpm on an empty state dir per run).
//   - a fresh store is brought up by EnsureTokenInitialized (the path
//     `pqvolt pkcs11 generate/import` takes);
//   - a live store is left alone: no onInit, no C_InitToken, the store files
//     are byte-identical afterwards and the key still works;
//   - an initialized store without a user PIN is exempt for this module only:
//     the generic rule refuses it, the sealed module re-initializes it.
// No PIN is logged.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
)

const rl22PIN = "rl22-test-pin" // test-only value, never logged

func rl22StoreDigest(t *testing.T, dir string) string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(b))
		h.Write(b)
	}
	return fmt.Sprintf("%d files, sha256 %x", len(names), h.Sum(nil)[:8])
}

func slotFlags(t *testing.T, m *Module, label string) (uintptr, uintptr) {
	t.Helper()
	if err := m.initialize(); err != nil {
		t.Fatal(err)
	}
	slot, flags, err := m.findSlot(label)
	if err != nil {
		t.Fatal(err)
	}
	return slot, flags
}

func TestSwtpmRL22InitTokenExemption(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// 1. Fresh store: needs init, sealed model, init runs once.
	path, label := swtpmFreshStore(t)
	store := os.Getenv("WOLFPKCS11_TOKEN_PATH")
	t.Logf("fresh store: %s", rl22StoreDigest(t, store))
	var ct []byte
	func() {
		m, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = m.Close() }()
		slot, flags := slotFlags(t, m, label)
		t.Logf("fresh: flags %#x TOKEN_INITIALIZED=%v USER_PIN_INITIALIZED=%v needsInit=%v sealed=%v",
			flags, flags&CKF_TOKEN_INITIALIZED != 0, flags&CKF_USER_PIN_INITIALIZED != 0,
			tokenNeedsInit(flags), m.sealedWolfSlot(slot))
		if !tokenNeedsInit(flags) || !m.sealedWolfSlot(slot) {
			t.Fatal("a fresh built-in store must need init and report the sealed model")
		}
		calls := 0
		inited, err := m.EnsureTokenInitialized(label, rl22PIN, func() { calls++ })
		if err != nil || !inited || calls != 1 {
			t.Fatalf("fresh store: inited=%v err=%v onInit=%d, want true/nil/1", inited, err, calls)
		}
		_, flags = slotFlags(t, m, label)
		t.Logf("after init: flags %#x needsInit=%v", flags, tokenNeedsInit(flags))
		if tokenNeedsInit(flags) {
			t.Fatal("token still needs init after EnsureTokenInitialized")
		}
		s, err := m.OpenSessionRW(label)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if err := s.Login(rl22PIN); err != nil {
			t.Fatalf("login after init: %v", err)
		}
		if _, err := s.GenerateAESKey("rl22", 256); err != nil {
			t.Fatal(err)
		}
		ct = aesRoundTrip(t, s, "rl22", nil)
	}()

	// 2. Live store, reopened: left alone, byte-identical, key unchanged.
	before := rl22StoreDigest(t, store)
	t.Logf("initialized store: %s", before)
	func() {
		m, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = m.Close() }()
		calls := 0
		inited, err := m.EnsureTokenInitialized(label, rl22PIN, func() { calls++ })
		t.Logf("second EnsureTokenInitialized: inited=%v err=%v onInit=%d", inited, err, calls)
		if err != nil || inited || calls != 0 {
			t.Fatal("a live store must be left untouched")
		}
		// Also with a different PIN: still no init, nothing wiped.
		inited, err = m.EnsureTokenInitialized(label, "rl22-other", func() { calls++ })
		if err != nil || inited || calls != 0 {
			t.Fatalf("live store, other PIN: inited=%v err=%v onInit=%d", inited, err, calls)
		}
	}()
	after := rl22StoreDigest(t, store)
	t.Logf("store after second call: %s (unchanged=%v)", after, after == before)
	if after != before {
		t.Fatal("the store changed on a no-op EnsureTokenInitialized")
	}
	withSession(t, path, label, func(m *Module, s *Session) {
		if err := s.Login(rl22PIN); err != nil {
			t.Fatalf("login after reload: %v", err)
		}
		aesRoundTrip(t, s, "rl22", ct)
	})
	t.Log("live store: key still there, same AES key after reload")

	// 3. Exemption: initialized but no user PIN. Generic rule refuses; the
	// sealed module re-initializes its own store.
	path, label = swtpmFreshStore(t)
	m, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	slot, _ := slotFlags(t, m, label)
	if err := m.initToken(slot, label, rl22PIN); err != nil {
		t.Fatal(err)
	}
	_, flags := slotFlags(t, m, label)
	t.Logf("after C_InitToken only: flags %#x TOKEN_INITIALIZED=%v USER_PIN_INITIALIZED=%v",
		flags, flags&CKF_TOKEN_INITIALIZED != 0, flags&CKF_USER_PIN_INITIALIZED != 0)
	if flags&CKF_TOKEN_INITIALIZED == 0 || flags&CKF_USER_PIN_INITIALIZED != 0 {
		t.Fatalf("setup: flags %#x, want initialized without a user PIN", flags)
	}
	generic := refuseInitOfInitializedToken(flags, false)
	t.Logf("generic rule (non-built-in module): refused=%v", errors.Is(generic, ErrTokenAlreadyInitialized))
	if !errors.Is(generic, ErrTokenAlreadyInitialized) {
		t.Fatal("the generic rule must refuse an initialized token without a user PIN")
	}
	if err := refuseInitOfInitializedToken(flags, true); err != nil {
		t.Fatalf("sealed module must be exempt: %v", err)
	}
	calls := 0
	inited, err := m.EnsureTokenInitialized(label, rl22PIN, func() { calls++ })
	t.Logf("sealed module, initialized without user PIN: inited=%v err=%v onInit=%d", inited, err, calls)
	if err != nil || !inited || calls != 1 {
		t.Fatal("the sealed module's own store must be (re)initialized")
	}
	s, err := m.OpenSessionRW(label)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Login(rl22PIN); err != nil {
		t.Fatalf("login after exempt init: %v", err)
	}
}
