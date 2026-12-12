package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iluxav/nvolt/internal/crypto"
	"github.com/iluxav/nvolt/internal/git"
	"github.com/iluxav/nvolt/internal/vault"
	"github.com/iluxav/nvolt/pkg/core/hybrid"
)

// secretSource reads environments the way pull does (local vault as base
// layer, -p projects on top, signed vaults verified), with this machine's
// keys loaded once for every environment read. It prints no progress, so
// `pqvolt otp KEY` keeps stdout for the code.
type secretSource struct {
	projects []ProjectResolvedInfo
	named    []string
	signed   []*signedCtx
	ck       hybrid.ClassicalKey
	closeDec func() error
	pq       hybrid.PQKey
}

// openSecretSource resolves projects like pull, brings an org vault up to
// date and loads this machine's keys.
func openSecretSource(projects []string) (*secretSource, error) {
	if err := EnsureMachineInitialized(); err != nil {
		return nil, err
	}
	ps, err := resolveProjects(projects)
	if err != nil {
		return nil, err
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("no vault found")
	}
	if vault.IsGlobalMode(ps[0].VaultPath) {
		if err := git.SafePull(vault.GetRepoPathFromVault(ps[0].VaultPath)); err != nil {
			return nil, fmt.Errorf("failed to pull from repository: %w", err)
		}
	}
	for _, p := range ps {
		if err := checkProjectHistory(p.VaultPath); err != nil {
			return nil, err
		}
	}
	sc, err := openSignedProjects(ps)
	if err != nil {
		return nil, err
	}
	s := &secretSource{projects: ps, named: projects, signed: sc}
	s.ck, s.closeDec, err = loadClassicalKey()
	if err != nil {
		s.close()
		return nil, fmt.Errorf("failed to load machine key: %w", err)
	}
	if s.pq, err = loadPQKey(); err != nil {
		s.close()
		return nil, fmt.Errorf("failed to load machine pq key: %w", err)
	}
	return s, nil
}

func (s *secretSource) close() {
	if s.closeDec != nil {
		_ = s.closeDec()
		s.closeDec = nil
	}
	for _, c := range s.signed {
		c.close()
	}
}

// load decrypts every secret of env (later projects win, like pull). An
// environment this machine cannot open is an error.
func (s *secretSource) load(env string) (map[string]string, error) {
	all := map[string]string{}
	for i, p := range s.projects {
		got, err := s.loadProject(i, env)
		if err != nil {
			if p.Local && len(s.named) > 0 {
				continue // the local vault is only the base layer of -p (as in pull)
			}
			return nil, fmt.Errorf("project '%s': %w", p.DisplayName, err)
		}
		for k, v := range got {
			all[k] = v
		}
	}
	return all, nil
}

func (s *secretSource) loadProject(i int, env string) (map[string]string, error) {
	p := s.projects[i]
	if sc := s.signed[i]; sc != nil {
		return signedSecrets(sc, env, s.ck, s.pq)
	}
	paths := vault.GetVaultPaths(p.VaultPath, p.ProjectName)
	mk, err := vault.UnwrapMasterKey(paths, env, s.ck, s.pq)
	if err != nil {
		return nil, fmt.Errorf("failed to unwrap master key: %w", err)
	}
	defer crypto.ZeroBytes(mk)
	files, err := vault.ListFiles(paths.GetSecretsPath(env))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, f := range files {
		key, ok := strings.CutSuffix(filepath.Base(f), ".enc.json")
		if !ok || key == "" {
			continue
		}
		enc, err := vault.LoadEncryptedSecret(paths, env, key)
		if err != nil {
			return nil, fmt.Errorf("secret %s: %w", key, err)
		}
		v, err := vault.DecryptSecret(mk, enc)
		if err != nil {
			return nil, fmt.Errorf("secret %s: %w", key, err)
		}
		out[key] = v
	}
	return out, nil
}

// envs lists the environment names of every project (sorted, no duplicates).
func (s *secretSource) envs() ([]string, error) {
	seen := map[string]bool{}
	for i, p := range s.projects {
		dir := vault.GetVaultPaths(p.VaultPath, p.ProjectName).Secrets
		if sc := s.signed[i]; sc != nil {
			dir = sc.sv.SecretsDir
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, e := range ents {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				seen[e.Name()] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for e := range seen {
		out = append(out, e)
	}
	sort.Strings(out)
	return out, nil
}

// projectLabel names where the entries come from, for export names:
// the -p project(s), else the detected project, else "local".
func (s *secretSource) projectLabel() string {
	if len(s.named) > 0 {
		return strings.Join(s.named, "+")
	}
	for _, p := range s.projects {
		if p.ProjectName != "" {
			return p.ProjectName
		}
	}
	return "local"
}
