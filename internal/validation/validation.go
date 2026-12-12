// Package validation checks names the CLI takes from the command line before
// they become path components in a vault or arguments of git. The rules are
// the shared ones of pkg/core (the apps use the same), and an error never
// repeats the rejected value (internal/errors.NewInvalidInput).
package validation

import (
	"github.com/iluxav/nvolt/internal/errors"
	"github.com/iluxav/nvolt/pkg/core/projectname"
)

// ValidateEnvironmentName validates an environment name (-e).
func ValidateEnvironmentName(env string) error {
	if err := projectname.ValidateEnvironment(env); err != nil {
		return errors.NewInvalidInput("environment", err.Error())
	}
	return nil
}

// ValidateProjectName validates a project name (-p).
func ValidateProjectName(project string) error {
	if err := projectname.ValidateProject(project); err != nil {
		return errors.NewInvalidInput("project", err.Error())
	}
	return nil
}
