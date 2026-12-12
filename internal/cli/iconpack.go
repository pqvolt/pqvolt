package cli

import (
	"fmt"

	"github.com/iluxav/nvolt/internal/ui"
	"github.com/iluxav/nvolt/pkg/core/dotenv"
	"github.com/iluxav/nvolt/pkg/core/iconpack"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
	"github.com/spf13/cobra"
)

// `pqvolt icon-pack add KEY pack.zip`: the ledger names `pqvolt otp icon-pack
// add`; the otp command group does not exist on this branch yet, so the
// command lives at the top level for now (move it under `otp` when that lands).

var iconPackCmd = &cobra.Command{
	Use:   "icon-pack",
	Short: "Store issuer icon packs (Aegis format) as vault secrets",
	Long: `Store an Aegis-format icon pack (a ZIP with pack.json and SVG/PNG/JPEG icons)
as a vault secret, so the pqvolt apps show issuer icons for the OTP entries of
everyone with access to the environment.`,
}

var iconPackAddCmd = &cobra.Command{
	Use:   "add KEY pack.zip",
	Short: "Check an icon pack and store it as a vault secret",
	Long: `Check an Aegis-format icon pack and store it as the secret KEY
(pqvolt:iconpack:v1). The apps use it to show issuer icons; pqvolt run and
pull skip it, and pqvolt pull -k KEY -o pack.zip gives the ZIP back.

The pack is checked first and refused when it is not a valid pack: pack.json
(uuid, name, version, icons with filename and issuer), every listed icon
present, no unsafe ZIP paths or links, a ZIP of at most 10 MB, at most 50 MB
unpacked, 1 MB per file and 10000 icons.

Every version of the pack stays in the vault's git history and is cloned by
every device: keep vault packs for your organisation's own icons and use the
downloadable public packs in the apps for the big ones.

Examples:
  pqvolt icon-pack add ICONS our-icons.zip
  pqvolt icon-pack add ICONS our-icons.zip -e production --dry-run`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		environment, _ := cmd.Flags().GetString("env")
		project, _ := cmd.Flags().GetString("project")
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		return runIconPackAdd(args[0], args[1], environment, project, dryRun)
	},
}

// runIconPackAdd checks the pack, wraps it and pushes it like `push -k`.
func runIconPackAdd(key, zipPath, environment, project string, dryRun bool) error {
	if !dotenv.ValidKey(key) {
		return fmt.Errorf("%q is not a valid key name (letters, digits, '_', '.', '-'; not starting with a digit, '.' or '-')", key)
	}
	data, err := readSecretFile(zipPath)
	if err != nil {
		return err
	}
	p, err := iconpack.Parse(data, iconpack.MaxVaultZipBytes)
	if err != nil {
		return fmt.Errorf("%s: %w", zipPath, err)
	}
	value, err := pqvalue.WrapIconPack(data)
	if err != nil {
		return fmt.Errorf("%s: %w", zipPath, err)
	}
	ui.Info(fmt.Sprintf("Icon pack: %s, version %d, %d icons (%d KB)", p.Name, p.Version, len(p.Icons), (len(data)+1023)/1024))
	// The value starts with "pqvolt:", so resolveFileValues leaves it as it is.
	return runPush("", environment, project, []string{key + "=" + value}, dryRun)
}

func init() {
	iconPackAddCmd.Flags().StringP("env", "e", "default", "Environment name")
	iconPackAddCmd.Flags().StringP("project", "p", "", "Project name (auto-detected if not specified)")
	iconPackAddCmd.Flags().Bool("dry-run", false, "Check the pack and show what would be done without making any changes")
	iconPackCmd.AddCommand(iconPackAddCmd)
	rootCmd.AddCommand(iconPackCmd)
}
