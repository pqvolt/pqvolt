package vault

import (
	"testing"

	"github.com/iluxav/nvolt/pkg/core/keytags"
	"github.com/iluxav/nvolt/pkg/types"
)

// key_source.module is a path on this computer: the shared vault's machine
// file never gets it (ruling 2026-12-12); module_kind keeps the tags.
func TestPublicMachineInfoDropsModule(t *testing.T) {
	cases := []struct {
		module, uri, kind string
		tag               string
	}{
		{`C:\Program Files\OpenSC Project\OpenSC\pkcs11\opensc-pkcs11.dll`, "pkcs11:token=PIV_II;id=%01", "piv", keytags.HW},
		{"embedded", "pkcs11:token=wolfPKCS11;id=%01", "tpm", keytags.TPM},
		{"/usr/lib/softhsm/libsofthsm2.so", "pkcs11:token=x;id=%01", "software", keytags.SW},
		{"/opt/vendor/hsm.so", "pkcs11:token=x;id=%01", "token", keytags.PKCS11},
	}
	for _, c := range cases {
		mi := &types.MachineInfo{ID: "m", KeySource: &types.KeySource{Source: "pkcs11", Module: c.module, URI: c.uri}}
		pub := PublicMachineInfo(mi)
		if pub.KeySource.Module != "" {
			t.Errorf("%s: module %q went into the vault record", c.module, pub.KeySource.Module)
		}
		if pub.KeySource.ModuleKind != c.kind {
			t.Errorf("%s: module_kind %q, want %q", c.module, pub.KeySource.ModuleKind, c.kind)
		}
		if mi.KeySource.Module != c.module {
			t.Errorf("%s: the local machine info was changed", c.module)
		}
		tags := keytags.KeySourceTags(pub.KeySource)
		if len(tags) != 1 || tags[0] != c.tag {
			t.Errorf("%s: tags from the vault record %v, want [%s]", c.module, tags, c.tag)
		}
		if got := keytags.KeySourceTags(mi.KeySource); len(got) != 1 || got[0] != c.tag {
			t.Errorf("%s: tags from the local config %v, want [%s]", c.module, got, c.tag)
		}
	}
}
