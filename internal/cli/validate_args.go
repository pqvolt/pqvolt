package cli

import "github.com/iluxav/nvolt/internal/validation"

// checkEnvProject refuses an environment or project name that could escape
// the vault or name a special file (review rc1 L10): the shared rules of
// pkg/core/projectname, the same as the apps. Empty project names are
// skipped (auto-detected later, always sanitized). The error never repeats
// the value.
func checkEnvProject(environment string, projects ...string) error {
	if err := validation.ValidateEnvironmentName(environment); err != nil {
		return err
	}
	for _, p := range projects {
		if p == "" {
			continue
		}
		if err := validation.ValidateProjectName(p); err != nil {
			return err
		}
	}
	return nil
}
