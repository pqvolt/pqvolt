package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/iluxav/nvolt/internal/ui"
	"github.com/iluxav/nvolt/pkg/core/dotenv"
	"github.com/iluxav/nvolt/pkg/core/otp"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var otpCmd = &cobra.Command{
	Use:   "otp KEY",
	Short: "TOTP codes: show a code, add, import and export OTP entries",
	Long: `Show the current TOTP code of an OTP entry (a secret holding an otpauth://totp
URI, stored as "pqvolt:otp:<URI>"). Only the code goes to stdout.

  pqvolt otp GITHUB_OTP -e prod          # prints the current code
  pqvolt otp GITHUB_OTP -e prod --qr     # the URI as a QR code (terminal only)
  pqvolt otp add GITHUB_OTP -e prod      # paste the otpauth:// URI at the prompt
  pqvolt otp import -e prod              # Google Authenticator export or Aegis JSON
  pqvolt otp export -e prod              # otpauth-migration QR codes for other apps
  pqvolt otp GITHUB_OTP -e prod --icon github     # icon from an installed icon pack
  pqvolt otp GITHUB_OTP -e prod --image logo.png  # own icon (PNG, max 16 KB, 128 px)
  pqvolt otp icon-pack add ICONS pack.zip -e prod # store an Aegis icon pack

Supported: TOTP with SHA1, SHA256 or SHA512, 6 to 8 digits and any period,
and Steam Guard (issuer Steam). Not supported, refused: HOTP (every code would
change the vault), mOTP and Yandex.

pqvolt run and pull leave OTP entries out; pull -k KEY -o FILE writes the
plain URI. Do not keep a site's password and its TOTP seed in the same
environment: whoever can read one can read both.

--qr draws the QR code on the terminal's alternate screen (nothing stays in
the scrollback) and refuses to run without a terminal. Anyone who sees the
QR code can make codes for that account. The QR code and otp export leave
the icon= and image= parameters out; pull -k KEY -o FILE keeps them.

Custom icons (shown by the pqvolt apps): --icon names an icon of an
installed icon pack, as "<pack uuid>/<filename>" or an issuer name;
--image FILE stores the entry's own icon in the entry (image=), a PNG of at
most 16 KB and 128 x 128 px (never a URL, nothing is fetched); --reset-icon
removes both. Each sets the entry's custom icon as a whole (the other one is
removed). The apps show: own image, else icon=, else the first icon pack
(vault packs, then downloaded ones) matching the issuer, else a letter.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, _ := cmd.Flags().GetString("env")
		projects, _ := cmd.Flags().GetStringSlice("project")
		qr, _ := cmd.Flags().GetBool("qr")
		if err := otpCheckNames(env, projects...); err != nil {
			return err
		}
		ic, err := iconFlags(cmd)
		if err != nil {
			return err
		}
		if ic.set() {
			if qr {
				return errors.New("--qr cannot be combined with --icon, --image or --reset-icon")
			}
			if len(projects) > 1 {
				return errors.New("--icon, --image and --reset-icon change one entry: give at most one -p")
			}
			project := ""
			if len(projects) == 1 {
				project = projects[0]
			}
			return runOTPSetIcon(env, project, args[0], ic)
		}
		if qr {
			if err := requireTerminal(); err != nil {
				return err
			}
			enableVT()
		}
		// stdout carries only the code
		ui.SetOutput(os.Stderr)
		defer ui.SetOutput(os.Stdout)
		return runOTPCode(os.Stdout, env, projects, args[0], qr, time.Now())
	},
}

var otpAddCmd = &cobra.Command{
	Use:   "add KEY",
	Short: "Store an otpauth:// URI as an OTP entry (read from a prompt or stdin)",
	Long: `Store a TOTP account as the secret KEY. The otpauth:// URI is read from a hidden
prompt, or from stdin when it is not a terminal; never from the command line
(shell history, process list).

  pqvolt otp add GITHUB_OTP -e prod
  pbpaste | pqvolt otp add GITHUB_OTP -e prod

The URI is checked and stored in its standard form ("pqvolt:otp:otpauth://totp/...").
The custom icon parameters are kept: icon= (an icon pack reference) and
image= when it is an inline PNG (data:image/png;base64,..., at most 16 KB and
128 x 128 px; a larger or non-PNG image is refused). An image= URL (FreeOTP)
is never fetched and is dropped, like every other parameter pqvolt does not
use; the dropped names are listed. --icon and --image set the custom icon
here (see pqvolt otp --help). A URI with an image is long: a terminal prompt
takes about 4000 characters, so pipe such a URI on stdin. An existing KEY is
only replaced with --force. For a Google Authenticator export
(otpauth-migration://) use pqvolt otp import.`,
	Args: func(cmd *cobra.Command, args []string) error {
		for _, a := range args {
			if otp.IsURI(a) || strings.Contains(a, "://") {
				return errURIOnArgv
			}
		}
		return cobra.ExactArgs(1)(cmd, args)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		env, _ := cmd.Flags().GetString("env")
		project, _ := cmd.Flags().GetString("project")
		force, _ := cmd.Flags().GetBool("force")
		if err := otpCheckNames(env, project); err != nil {
			return err
		}
		ic, err := iconFlags(cmd)
		if err != nil {
			return err
		}
		return runOTPAdd(env, project, args[0], force, ic)
	},
}

var otpImportCmd = &cobra.Command{
	Use:   "import [FILE]",
	Short: "Import a Google Authenticator export or an Aegis JSON export",
	Long: `Import TOTP accounts as OTP entries, one secret per account:

  - Google Authenticator: "Transfer accounts" QR codes, otpauth-migration://offline?data=...
    (scan each QR code with any QR reader and paste the URI; one per line, all QR codes
    of a batch in one go)
  - Aegis: an UNENCRYPTED JSON export (delete that file afterwards)
  - otpauth://totp URIs, one per line

The input is FILE, else stdin when it is not a terminal, else a hidden prompt
(empty line to finish). Never the command line.

Each account becomes KEY = <prefix><ISSUER>_<ACCOUNT> (letters and digits,
upper case). An existing key is never replaced: the account is listed as
skipped. HOTP, mOTP, Yandex and unusable accounts are listed and skipped.

  pqvolt otp import -e prod
  pqvolt otp import aegis-export.json -e prod --prefix TOTP_`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, _ := cmd.Flags().GetString("env")
		project, _ := cmd.Flags().GetString("project")
		prefix, _ := cmd.Flags().GetString("prefix")
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		if err := otpCheckNames(env, project); err != nil {
			return err
		}
		file := ""
		if len(args) == 1 {
			file = args[0]
		}
		return runOTPImport(env, project, file, prefix, dryRun)
	},
}

var otpExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Show OTP entries as Google Authenticator export QR codes (terminal only)",
	Long: `Export the OTP entries of one or more environments as otpauth-migration QR codes
that Google Authenticator and most other authenticator apps import, about 10
accounts per QR code ("1 of N"). Account names carry project/environment.

  pqvolt otp export -e prod
  pqvolt otp export -e prod -e staging
  pqvolt otp export -p myapp --all-envs

Only environments this machine can open are exported; the others are listed
as skipped. Entries the format cannot carry (a period other than 30 s,
7 digits, Steam Guard) are left out and listed by name: show them one by one
with pqvolt otp KEY --qr. Nothing is ever converted.

You are asked to confirm first. The QR codes are drawn on the terminal's
alternate screen, one at a time (Enter for the next), and nothing stays in the
scrollback; without a terminal the command refuses to run. A copy in another
app cannot be revoked: to take access away, change the seed at the site.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		envs, _ := cmd.Flags().GetStringArray("env")
		project, _ := cmd.Flags().GetString("project")
		all, _ := cmd.Flags().GetBool("all-envs")
		if err := otpCheckNames("", append([]string{project}, envs...)...); err != nil {
			return err
		}
		if all && len(envs) > 0 {
			return errors.New("--all-envs and -e cannot be combined")
		}
		if !all && len(envs) == 0 {
			envs = []string{"default"}
		}
		if err := requireTerminal(); err != nil {
			return err
		}
		enableVT()
		return runOTPExport(os.Stdout, project, envs, all)
	},
}

// otpCheckNames refuses environment and project names that could leave the
// vault directory. (Package C adds checkEnvProject for every command; this
// keeps the otp commands safe on their own.)
func otpCheckNames(env string, more ...string) error {
	for _, n := range append([]string{env}, more...) {
		if n == "" {
			continue
		}
		if n == "." || n == ".." || strings.HasPrefix(n, ".") || strings.ContainsAny(n, `/\:`) || strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return fmt.Errorf("invalid environment or project name %q", n)
		}
	}
	return nil
}

// errURIOnArgv refuses an OTP URI given as an argument.
var errURIOnArgv = errors.New("the OTP URI is never given on the command line (shell history, process list): run pqvolt otp add KEY and paste it at the prompt, or pipe it on stdin")

// otpShowQR draws a QR code (tests replace it to see the text).
var otpShowQR = showQROnAltScreen

// otpStdin is where piped input is read from (tests replace it).
var otpStdin io.Reader = os.Stdin

// readHiddenLine reads one line from the terminal without echo.
var readHiddenLine = func(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

// otpConfirm asks a yes/no question on the terminal (tests replace it).
var otpConfirm = func(w io.Writer, question string) bool {
	fmt.Fprintf(w, "%s [y/N] ", question)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

// maxImportBytes bounds piped or file input (an Aegis export with icons).
const maxImportBytes = otp.MaxAegisBytes

// readOTPInput reads the URI(s): from stdin when it is not a terminal,
// else from hidden prompts (multi: until an empty line).
func readOTPInput(prompt string, multi bool) (string, error) {
	if !stdinIsTerminal() {
		b, err := io.ReadAll(io.LimitReader(otpStdin, maxImportBytes+1))
		if err != nil {
			return "", err
		}
		if len(b) > maxImportBytes {
			return "", fmt.Errorf("input larger than %d MB", maxImportBytes>>20)
		}
		return string(b), nil
	}
	if !multi {
		return readHiddenLine(prompt)
	}
	var lines []string
	for i := 0; i < 100; i++ {
		l, err := readHiddenLine(prompt)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(l) == "" {
			break
		}
		lines = append(lines, l)
		prompt = "Next URI (input hidden, empty line to finish): "
	}
	return strings.Join(lines, "\n"), nil
}

// otpValue finds key in secrets and returns its OTP key.
func otpValue(secrets map[string]string, key, env string) (*otp.Key, error) {
	v, ok := secrets[key]
	if !ok {
		return nil, fmt.Errorf("secret %s not found in environment '%s'", key, env)
	}
	k, isOTP, err := otp.FromValue(v)
	if !isOTP {
		if info := pqvalue.Type(v); info.Typed && !info.Known {
			return nil, fmt.Errorf("secret %s: %w", key, pqvalue.ErrUnknownType)
		}
		return nil, fmt.Errorf("secret %s is not an OTP entry (store one with pqvolt otp add %s)", key, key)
	}
	if err != nil {
		return nil, fmt.Errorf("secret %s: %w", key, err)
	}
	return k, nil
}

func runOTPCode(w io.Writer, env string, projects []string, key string, qr bool, now time.Time) error {
	src, err := openSecretSource(projects)
	if err != nil {
		return err
	}
	defer src.close()
	secrets, err := src.load(env)
	if err != nil {
		return err
	}
	k, err := otpValue(secrets, key, env)
	clear(secrets)
	if err != nil {
		return err
	}
	if qr {
		caption := []string{
			fmt.Sprintf("%s: %s (environment %s)", key, k.Name(), env),
			"Anyone who sees this QR code can make codes for this account.",
		}
		// icon= and image= are left out of the QR code (ruling: QR size, other apps do not use them)
		return otpShowQR(w, k.ShareURI(), os.Getenv("NO_COLOR") != "", caption, "Press Enter to close ")
	}
	fmt.Fprintln(w, k.Code(now))
	ui.Info("%s", ui.Gray(fmt.Sprintf("%s, valid for %d s", k.Name(), k.Remaining(now))))
	return nil
}

func runOTPAdd(env, project, key string, force bool, ic iconChoice) error {
	if strings.Contains(key, "://") || strings.Contains(key, "=") {
		return errURIOnArgv
	}
	if !dotenv.ValidKey(key) {
		return fmt.Errorf("%q is not a valid key name (letters, digits, '_', '.', '-'; not starting with a digit, '.' or '-')", key)
	}
	in, err := readOTPInput("otpauth:// URI (input hidden): ", false)
	if err != nil {
		return err
	}
	uri := strings.TrimSpace(in)
	if strings.ContainsAny(uri, "\r\n") {
		return errors.New("one otpauth:// URI expected (several lines given): use pqvolt otp import for several accounts")
	}
	if otp.IsMigrationURI(uri) {
		return errors.New("this is a Google Authenticator export (otpauth-migration://): use pqvolt otp import")
	}
	k, err := otp.Parse(uri)
	if err != nil {
		return err
	}
	if extra := otp.UnknownParams(uri); len(extra) > 0 {
		ui.Info("%s", fmt.Sprintf("Ignored URI parameters: %s", strings.Join(extra, ", ")))
	}
	ic.apply(k)
	wrapped, err := pqvalue.WrapOTP(k.URI())
	if err != nil {
		return err
	}
	err = pushWith(env, project, false, func(t *pushTarget) (map[string]string, error) {
		there, err := t.exists(key)
		if err != nil {
			return nil, err
		}
		if there && !force {
			return nil, fmt.Errorf("%s already exists in environment '%s' (use --force to replace it)", key, env)
		}
		return map[string]string{key: wrapped}, nil
	})
	if err != nil {
		return err
	}
	ui.Success("%s", fmt.Sprintf("OTP entry %s: %s", key, k.Name()))
	return nil
}

// importEntry is one account found in import input.
type importEntry struct {
	name string // display name
	key  *otp.Key
	err  error
}

// parseImport reads import input: an Aegis JSON export, or lines of
// otpauth-migration:// and otpauth:// URIs. It returns the accounts and
// warnings (missing QR codes of a batch). A line that is no OTP URI fails
// the whole input (its text is never printed).
func parseImport(text string) ([]importEntry, []string, error) {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil, nil, errors.New("no input")
	}
	var out []importEntry
	if strings.HasPrefix(t, "{") {
		es, err := otp.ParseAegis([]byte(t))
		if err != nil {
			return nil, nil, err
		}
		for _, e := range es {
			out = append(out, importEntry{e.Name, e.Key, e.Err})
		}
		return out, nil, nil
	}
	type batch struct {
		size int
		seen map[int]bool
	}
	batches := map[int]*batch{}
	var uriWarn []string
	for i, line := range strings.Split(t, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch {
		case otp.IsMigrationURI(line):
			m, err := otp.ParseMigrationURI(line)
			if err != nil {
				return nil, nil, fmt.Errorf("line %d: %w", i+1, err)
			}
			if m.BatchSize > 1 {
				b := batches[m.BatchID]
				if b == nil {
					b = &batch{size: m.BatchSize, seen: map[int]bool{}}
					batches[m.BatchID] = b
				}
				if b.seen[m.BatchIndex] {
					return nil, nil, fmt.Errorf("line %d: QR code %d of %d given twice", i+1, m.BatchIndex+1, m.BatchSize)
				}
				b.seen[m.BatchIndex] = true
			}
			for _, e := range m.Entries {
				out = append(out, importEntry{e.Name, e.Key, e.Err})
			}
		case otp.IsURI(line):
			k, err := otp.Parse(line)
			name := fmt.Sprintf("line %d", i+1)
			if k != nil {
				name = k.Name()
				if extra := otp.UnknownParams(line); len(extra) > 0 {
					uriWarn = append(uriWarn, fmt.Sprintf("line %d: ignored URI parameters: %s", i+1, strings.Join(extra, ", ")))
				}
			}
			out = append(out, importEntry{name, k, err})
		default:
			return nil, nil, fmt.Errorf("line %d is not an otpauth:// or otpauth-migration:// URI", i+1)
		}
	}
	var warn []string
	for _, b := range batches {
		if len(b.seen) < b.size {
			var missing []string
			for j := 0; j < b.size; j++ {
				if !b.seen[j] {
					missing = append(missing, fmt.Sprint(j+1))
				}
			}
			warn = append(warn, fmt.Sprintf("the export has %d QR codes; QR code %s of %d not given: import it too", b.size, strings.Join(missing, ", "), b.size))
		}
	}
	sort.Strings(warn)
	return out, append(warn, uriWarn...), nil
}

// keyPart is s in upper case with everything but letters and digits
// turned into single '_'.
func keyPart(s string) string {
	var b strings.Builder
	us := false
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			us = false
		} else if !us && b.Len() > 0 {
			b.WriteByte('_')
			us = true
		}
	}
	return strings.TrimRight(b.String(), "_")
}

// importKeyName is <prefix><ISSUER>_<ACCOUNT>, at most 100 characters.
func importKeyName(prefix string, k *otp.Key) string {
	parts := []string{}
	if p := keyPart(k.Issuer); p != "" {
		parts = append(parts, p)
	}
	if p := keyPart(k.Account); p != "" {
		parts = append(parts, p)
	}
	n := strings.Join(parts, "_")
	if n == "" {
		n = "ENTRY"
	}
	n = prefix + n
	if len(n) > 100 {
		n = strings.TrimRight(n[:100], "_")
	}
	return n
}

func runOTPImport(env, project, file, prefix string, dryRun bool) error {
	if prefix != "" && !dotenv.ValidKey(prefix+"X") {
		return fmt.Errorf("--prefix %q does not make valid key names", prefix)
	}
	var text string
	if file != "" {
		b, err := readSecretFile(file)
		if err != nil {
			return err
		}
		text = string(b)
	} else {
		in, err := readOTPInput("otpauth-migration:// or otpauth:// URI (input hidden, empty line to finish): ", true)
		if err != nil {
			return err
		}
		text = in
	}
	entries, warns, err := parseImport(text)
	text = ""
	if err != nil {
		return err
	}
	for _, w := range warns {
		ui.Warning("%s", w)
	}

	var refused []string
	type named struct {
		key  string
		name string
		k    *otp.Key
	}
	var good []named
	used := map[string]bool{}
	for _, e := range entries {
		if e.err != nil {
			refused = append(refused, fmt.Sprintf("%s: %v", e.name, e.err))
			continue
		}
		base := importKeyName(prefix, e.key)
		key := base
		for i := 2; used[key]; i++ {
			key = fmt.Sprintf("%s_%d", base, i)
		}
		used[key] = true
		good = append(good, named{key, e.name, e.key})
	}
	if len(refused) > 0 {
		ui.Warning("%s", fmt.Sprintf("%d account(s) not imported:", len(refused)))
		for _, r := range refused {
			ui.Info("  %s", r)
		}
	}
	if len(good) == 0 {
		return errors.New("nothing to import")
	}
	var skipped []string
	err = pushWith(env, project, dryRun, func(t *pushTarget) (map[string]string, error) {
		out := map[string]string{}
		for _, g := range good {
			there, err := t.exists(g.key)
			if err != nil {
				return nil, err
			}
			if there {
				skipped = append(skipped, g.key)
				continue
			}
			w, err := pqvalue.WrapOTP(g.k.URI())
			if err != nil {
				return nil, fmt.Errorf("%s: %w", g.name, err)
			}
			out[g.key] = w
			ui.Info("  %s  %s", g.key, ui.Gray(g.name))
		}
		if len(skipped) > 0 {
			ui.Warning("%s", fmt.Sprintf("already in environment '%s', not replaced: %s", env, strings.Join(skipped, ", ")))
		}
		if len(out) == 0 {
			return nil, errors.New("nothing to import: every account's key already exists")
		}
		return out, nil
	})
	return err
}

func runOTPExport(w io.Writer, project string, envs []string, all bool) error {
	var projects []string
	if project != "" {
		projects = []string{project}
	}
	src, err := openSecretSource(projects)
	if err != nil {
		return err
	}
	defer src.close()
	if all {
		if envs, err = src.envs(); err != nil {
			return err
		}
		if len(envs) == 0 {
			return errors.New("no environments found")
		}
	}
	label := src.projectLabel()
	var items []otp.ExportItem
	var skippedEnvs, notOTP []string
	var unusable []otp.ExportLeftOut
	envsUsed := map[string]bool{}
	for _, env := range envs {
		secrets, err := src.load(env)
		if err != nil {
			skippedEnvs = append(skippedEnvs, env)
			ui.Verbose("%s", fmt.Sprintf("environment %s: %v", env, err))
			continue
		}
		keys := make([]string, 0, len(secrets))
		for k := range secrets {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			v := secrets[key]
			where := label + "/" + env
			if !pqvalue.Is(v) {
				if otp.IsURI(v) {
					notOTP = append(notOTP, where+"/"+key)
				}
				continue
			}
			if pqvalue.Type(v).Type != pqvalue.TypeOTP {
				continue
			}
			k, _, err := otp.FromValue(v)
			if err != nil {
				unusable = append(unusable, otp.ExportLeftOut{Label: where + "/" + key, Reason: "unreadable OTP entry"})
				continue
			}
			acct := k.Account
			if acct == "" {
				acct = key
			}
			items = append(items, otp.ExportItem{Label: where + "/" + key, Key: k, Account: acct + " (" + where + ")"})
			envsUsed[env] = true
		}
		clear(secrets)
	}
	uris, left, err := otp.BuildMigration(items)
	if err != nil {
		return err
	}
	left = append(unusable, left...)
	if len(skippedEnvs) > 0 {
		ui.Warning("%s", fmt.Sprintf("skipped (this machine cannot open them): %s", strings.Join(skippedEnvs, ", ")))
	}
	if len(notOTP) > 0 {
		ui.Info("%s", fmt.Sprintf("Plain otpauth:// values are not OTP entries and are not exported: %s", strings.Join(notOTP, ", ")))
	}
	if len(left) > 0 {
		ui.Warning("%s", fmt.Sprintf("%d entr(y/ies) left out (the export format cannot carry them; show each with pqvolt otp KEY --qr -e ENV):", len(left)))
		for _, l := range left {
			ui.Info("  %s: %s", l.Label, l.Reason)
		}
	}
	if len(uris) == 0 {
		return errors.New("no OTP entries to export")
	}
	n := len(items) - (len(left) - len(unusable))
	q := fmt.Sprintf("Export %d OTP seed(s) from %d environment(s) as %d QR code(s)? Copies in other apps cannot be revoked", n, len(envsUsed), len(uris))
	if !otpConfirm(w, q) {
		return errors.New("export cancelled")
	}
	plain := os.Getenv("NO_COLOR") != ""
	for i, u := range uris {
		prompt := "Press Enter for the next QR code "
		if i == len(uris)-1 {
			prompt = "Press Enter to finish "
		}
		caption := []string{
			fmt.Sprintf("OTP export: QR code %d of %d", i+1, len(uris)),
			"Scan with Google Authenticator (Transfer accounts > Import) or another authenticator app.",
			"Anyone who sees this QR code can make codes for these accounts.",
		}
		if err := otpShowQR(w, u, plain, caption, prompt); err != nil {
			return err
		}
	}
	ui.Success("%s", fmt.Sprintf("Shown %d QR code(s)", len(uris)))
	return nil
}

func init() {
	otpCmd.Flags().StringP("env", "e", "default", "Environment name")
	otpCmd.Flags().StringSliceP("project", "p", []string{}, "Project name(s), as for pull")
	otpCmd.Flags().Bool("qr", false, "Show the otpauth:// URI as a QR code (terminal only, alternate screen)")
	addIconFlags(otpCmd)
	otpCmd.Flags().Bool("reset-icon", false, "Remove the entry's custom icon (icon= and image=)")

	otpAddCmd.Flags().StringP("env", "e", "default", "Environment name")
	otpAddCmd.Flags().StringP("project", "p", "", "Project name (auto-detected if not specified)")
	otpAddCmd.Flags().Bool("force", false, "Replace an existing KEY")
	addIconFlags(otpAddCmd)

	otpImportCmd.Flags().StringP("env", "e", "default", "Environment name")
	otpImportCmd.Flags().StringP("project", "p", "", "Project name (auto-detected if not specified)")
	otpImportCmd.Flags().String("prefix", "OTP_", "Prefix of the key names")
	otpImportCmd.Flags().Bool("dry-run", false, "Show what would be imported without writing")

	otpExportCmd.Flags().StringArrayP("env", "e", nil, "Environment (repeatable; default: default)")
	otpExportCmd.Flags().StringP("project", "p", "", "Project name (auto-detected if not specified)")
	otpExportCmd.Flags().Bool("all-envs", false, "Every environment of the project")

	otpCmd.AddCommand(otpAddCmd, otpImportCmd, otpExportCmd)
	rootCmd.AddCommand(otpCmd)
}
