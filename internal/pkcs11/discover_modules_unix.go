//go:build pkcs11 && !windows

package pkcs11

// p11KitProxyCandidates lists the common install paths of the p11-kit proxy
// module. When present, the proxy transparently exposes every token that any
// p11-kit-registered provider knows about, so it is the single best default:
// DetectModules surfaces it first.
var p11KitProxyCandidates = []string{
	"/usr/lib/x86_64-linux-gnu/p11-kit-proxy.so",
	"/usr/lib/p11-kit-proxy.so",
	"/usr/lib64/p11-kit-proxy.so",
	"/opt/homebrew/lib/p11-kit-proxy.so",
	"/usr/local/lib/p11-kit-proxy.so",
}

// DetectModules discovers PKCS#11 provider libraries on Unix-like systems and
// returns them deduped by resolved path. A p11-kit proxy (if any) is listed
// first as it aggregates every registered token; the common per-OS install
// paths (OpenSC, YubiKey ykcs11, p11-kit-client) follow, labeled by
// basename, then any library next to the pqvolt binary. Any entry whose path
// resolves to the proxy is skipped. Only modules that pass moduleTrusted
// (the trusted system folders or the binary's folder) are returned; see
// ModulesOutsideTrusted for the others.
func DetectModules() []DiscoveredModule {
	return appendEmbeddedOption(scanModules().mods, embeddedModuleAvailable)
}

// ModulesOutsideTrusted lists the modules discovery found outside the
// trusted folders. They are never loaded automatically; callers show them
// with OutsideModulesNote so the user can pick one with --pkcs11-module.
func ModulesOutsideTrusted() []string { return scanModules().outside }

func scanModules() moduleScan {
	paths := append(append([]string(nil), candidatesForOS()...), binaryDirModuleCandidates()...)
	return detectModulesUnix(p11KitProxyCandidates, paths)
}

// detectModulesUnix is the injectable core of DetectModules: it probes the
// given proxy and common-path candidate lists so tests can drive it with
// synthetic temp files instead of the real per-OS globals.
func detectModulesUnix(proxyCandidates, pathCandidates []string) moduleScan {
	var s moduleScan
	// A single p11-kit proxy, if installed, comes first.
	for _, path := range proxyCandidates {
		if s.add(path, DiscoveredModule{Name: "p11-kit", Label: "p11-kit (all registered tokens)", Source: "p11-kit"}) {
			break
		}
	}
	// Then each existing common-path provider, deduped against the proxy.
	for _, path := range pathCandidates {
		s.add(path, pathModule(path, "path"))
	}
	return s
}
