//go:build pkcs11 || tpm_static

package pkcs11

import (
	"fmt"
	"os"
)

// DefaultModulePath returns the path of the first PKCS#11 module discovered by
// DetectModules (a p11-kit proxy on Unix, a registry/common-path provider, a
// library next to the pqvolt binary, or the built-in wolfPKCS11 module). When
// nothing trusted is found, the error names the modules found outside the
// trusted folders with the flag that picks them, or else every common
// location probed, so callers know to pass --pkcs11-module explicitly.
//
// It lives behind the loader tags because DetectModules only exists when a
// loader is compiled in; the tag-free build carries no PKCS#11 loader at all.
func DefaultModulePath() (string, error) {
	if mods := DetectModules(); len(mods) > 0 {
		return mods[0].Path, nil
	}
	// Nothing discovered: reuse the per-OS candidate list to produce a
	// deterministic "not found" error naming where we looked.
	return defaultModulePathFrom(candidatesForOS(), ModulesOutsideTrusted())
}

func init() {
	moduleCandidates = func() []string {
		var out []string
		for _, m := range DetectModules() {
			out = append(out, m.Path)
		}
		return out
	}
	moduleOutside = ModulesOutsideTrusted
}

// ResolveModulePath resolves the PKCS#11 module path to use, in order of
// precedence: an explicit --module flag value, then the NVOLT_PKCS11_MODULE
// environment variable, then autodetection of common install locations. The
// value may be the "embedded" sentinel (materialized to a file by Open on
// load). A bare name or a relative path is accepted here and resolved once to
// an absolute path (ResolveModuleArg), the form that is stored and loaded.
func ResolveModulePath(flagValue string) (string, error) {
	if flagValue != "" {
		return ResolveModuleArg(flagValue)
	}
	if env := os.Getenv("NVOLT_PKCS11_MODULE"); env != "" {
		p, err := ResolveModuleArg(env)
		if err != nil {
			return "", fmt.Errorf("NVOLT_PKCS11_MODULE: %w", err)
		}
		return p, nil
	}
	path, err := DefaultModulePath()
	if err != nil {
		return "", fmt.Errorf("failed to resolve PKCS#11 module: %w", err)
	}
	return path, nil
}
