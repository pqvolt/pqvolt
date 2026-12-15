//go:build pkcs11 && windows

package pkcs11

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// DetectModules discovers PKCS#11 provider libraries on Windows. There is no
// universal standard location, so this is best-effort: it first reads known
// vendor registry keys (OpenSC, Yubico) to derive install directories, then
// well-known paths under Program Files, then any library next to the pqvolt
// binary. Results are deduped by resolved path; only modules that exist and
// pass moduleTrusted (Program Files, Program Files (x86), System32 or the
// binary's folder, plus the owner and UNC checks) are returned. A registry
// install folder elsewhere (C:\OpenSC, say) is never loaded automatically:
// see ModulesOutsideTrusted.
func DetectModules() []DiscoveredModule {
	return appendEmbeddedOption(scanModules().mods, embeddedModuleAvailable)
}

// ModulesOutsideTrusted lists the modules discovery found outside the
// trusted folders. They are never loaded automatically; callers show them
// with OutsideModulesNote so the user can pick one with --pkcs11-module.
func ModulesOutsideTrusted() []string { return scanModules().outside }

func scanModules() moduleScan {
	return detectModulesWindows(registryModuleCandidates(), envModuleCandidates(), binaryDirModuleCandidates())
}

// detectModulesWindows is the injectable core of DetectModules (tests pass
// temp files, and the paths the registry would give, without touching the
// registry).
func detectModulesWindows(registryCands, envCands, binCands []string) moduleScan {
	var s moduleScan
	for _, path := range registryCands {
		s.add(path, pathModule(path, "registry"))
	}
	for _, path := range envCands {
		s.add(path, pathModule(path, "path"))
	}
	for _, path := range binCands {
		s.add(path, pathModule(path, "path"))
	}
	return s
}

// registryModuleCandidates reads known vendor registry keys and derives the
// PKCS#11 DLL path from each install directory it finds (registryCandidatesFrom).
// The candidates are vetted like every other one: an install folder outside
// the trusted folders is only shown. Every read is
// best-effort and defensive: missing keys and unknown value names are
// tolerated (never panics). The exact value names below are guesses at the
// common installers' layout; when they are absent, readRegistryInstallDir
// enumerates the key's string values and picks one that looks like a path.
func registryModuleCandidates() []string { return registryCandidatesFrom(readRegistryInstallDir) }

// registryCandidatesFrom derives the module paths from the install folders
// readDir reports per registry key (tests pass a fake instead of the
// registry).
func registryCandidatesFrom(readDir func(key string) (string, bool)) []string {
	var out []string

	// OpenSC installer records its install directory; the module lives under
	// <dir>\pkcs11\opensc-pkcs11.dll.
	if dir, ok := readDir(`SOFTWARE\OpenSC Project\OpenSC`); ok {
		out = append(out, filepath.Join(dir, "pkcs11", "opensc-pkcs11.dll"))
	}

	// Yubico tools: probe a couple of known key locations. The precise DLL
	// name/layout varies by product, so we try the common ones under the
	// discovered directory.
	for _, key := range []string{
		`SOFTWARE\Yubico\YubiKey PIV Manager`,
		`SOFTWARE\Yubico\Yubico PIV Tool`,
		`SOFTWARE\Yubico`,
	} {
		dir, ok := readDir(key)
		if !ok {
			continue
		}
		out = append(out,
			filepath.Join(dir, "ykcs11.dll"),
			filepath.Join(dir, "bin", "libykcs11.dll"),
			filepath.Join(dir, "libykcs11.dll"),
		)
	}

	return out
}

// readRegistryInstallDir opens an HKLM subkey (64-bit view) and returns a
// directory path from it, best-effort. It first tries common install-dir value
// names, then falls back to enumerating all string values and returning the
// first that looks like a filesystem path. A missing key returns ok=false
// rather than erroring.
func readRegistryInstallDir(path string) (string, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.READ|registry.WOW64_64KEY)
	if err != nil {
		return "", false
	}
	defer func() { _ = k.Close() }()

	// Common install-dir value names used by installers. The empty name reads
	// the key's default value.
	for _, name := range []string{"Install_Dir", "InstallDir", "InstallLocation", "Path", ""} {
		if v, _, err := k.GetStringValue(name); err == nil && looksLikePath(v) {
			return v, true
		}
	}

	// Fall back: enumerate every string value and pick one that looks like a
	// path. This avoids hard-coding value names we cannot verify.
	names, err := k.ReadValueNames(0)
	if err != nil {
		return "", false
	}
	for _, name := range names {
		if v, _, err := k.GetStringValue(name); err == nil && looksLikePath(v) {
			return v, true
		}
	}

	return "", false
}

// looksLikePath reports whether v resembles a local Windows filesystem path
// (a drive-letter path like C:\...). UNC paths are not accepted: a registry
// value is writable by whoever installed the key, and a network share is
// not a place to load a module from (review L21).
func looksLikePath(v string) bool {
	return len(v) >= 3 && v[1] == ':' && (v[2] == '\\' || v[2] == '/')
}

// envModuleCandidates builds well-known PKCS#11 DLL paths from the Program
// Files environment variables, falling back to the default install roots when
// the variables are empty.
func envModuleCandidates() []string {
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	programFilesX86 := os.Getenv("ProgramFiles(x86)")
	if programFilesX86 == "" {
		programFilesX86 = `C:\Program Files (x86)`
	}

	var out []string
	for _, base := range []string{programFiles, programFilesX86} {
		out = append(out,
			filepath.Join(base, "OpenSC Project", "OpenSC", "pkcs11", "opensc-pkcs11.dll"),
			filepath.Join(base, "Yubico", "Yubico PIV Tool", "bin", "libykcs11.dll"),
			filepath.Join(base, "Yubico", "YubiKey PIV Manager", "ykcs11.dll"),
		)
	}
	return out
}
