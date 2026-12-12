package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/iluxav/nvolt/internal/ui"
	"github.com/iluxav/nvolt/pkg/core/atomicfile"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
)

// resolveFileValues turns `-k KEY=@file` values into the secret value: the
// file's content, stored in the pqvolt:file:v1 form when it is binary or
// larger than 128 KB (or would itself start with "pqvolt:"), as plain text
// otherwise (PEM, kubeconfig). "@@x" is the literal value "@x". It also warns
// about a plain otpauth:// value (use pqvolt otp add). Only the -k values are
// passed: values from a .env file are never read from files.
func resolveFileValues(kv map[string]string) error {
	for k, v := range kv {
		if rest, ok := strings.CutPrefix(v, "@@"); ok {
			kv[k] = "@" + rest
			continue
		}
		path, ok := strings.CutPrefix(v, "@")
		if !ok {
			warnPlainOTP(k, v)
			continue
		}
		if path == "" {
			return fmt.Errorf("-k %s=@: no file name (write @@ for a value that starts with @)", k)
		}
		data, err := readSecretFile(path)
		if err != nil {
			return fmt.Errorf("-k %s: %w", k, err)
		}
		if pqvalue.NeedsFileForm(data) || strings.HasPrefix(string(data), pqvalue.Prefix) {
			w, err := pqvalue.WrapFile(filepath.Base(path), data)
			if err != nil {
				return fmt.Errorf("-k %s: %w", k, err)
			}
			ui.Info(fmt.Sprintf("  %s stored as a file secret (%s, %d bytes)", k, filepath.Base(path), len(data)))
			kv[k] = w
			continue
		}
		kv[k] = string(data)
		warnPlainOTP(k, kv[k])
	}
	return nil
}

func warnPlainOTP(key, value string) {
	if strings.HasPrefix(value, "otpauth://") || strings.HasPrefix(value, "otpauth-migration://") {
		ui.Warning("%s", fmt.Sprintf("%s looks like an OTP URI: use pqvolt otp add so it is not passed to programs", key))
	}
}

// readSecretFile reads a regular file of at most pqvalue.MaxFileBytes.
func readSecretFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, pqvalue.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > pqvalue.MaxFileBytes {
		return nil, fmt.Errorf("%s is larger than %d MB, the limit of a secret", path, pqvalue.MaxFileBytes>>20)
	}
	return data, nil
}

// writeSecretValue writes the plain (prefix-stripped) content of one secret to
// out (`pull -k KEY -o FILE`) and returns the path written. Every type works:
// a file secret gives its original bytes (an existing directory as out gets
// the stored file name), an icon pack the plain ZIP, an OTP entry the plain
// URI text, a normal value the value. An unknown pqvolt: type is refused.
// Mode 0600; an existing file is only replaced with force; a symlink or
// non-regular file is never written through.
func writeSecretValue(key, value, out string, force bool) (string, error) {
	data, name, err := pqvalue.Plain(value)
	if err != nil {
		return "", fmt.Errorf("secret %s: %w", key, err)
	}
	if fi, err := os.Stat(out); err == nil && fi.IsDir() {
		if name == "" {
			return "", fmt.Errorf("%s is a directory: name the output file", out)
		}
		out = filepath.Join(out, name)
	}
	fi, err := os.Lstat(out)
	switch {
	case err == nil:
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a symbolic link: not writing secrets through it (remove the link first)", out)
		}
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file: not writing secrets there", out)
		}
		if !force {
			return "", fmt.Errorf("%s already exists (use --force to replace it)", out)
		}
		if err := atomicfile.Write(out, data, 0o600, 0o700); err != nil {
			return "", fmt.Errorf("failed to write %s: %w", out, err)
		}
	case os.IsNotExist(err):
		// O_EXCL: a file created meanwhile is not overwritten.
		if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
			return "", fmt.Errorf("failed to write %s: %w", out, err)
		}
		f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return "", fmt.Errorf("failed to write %s: %w", out, err)
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = os.Remove(out)
			return "", fmt.Errorf("failed to write %s: %w", out, werr)
		}
	default:
		return "", fmt.Errorf("failed to check %s: %w", out, err)
	}
	return out, nil
}

// skipTypedValues is the skip rule for run and pull: pqvolt: values never go
// to a program or a .env file. It prints the note when something was left out.
func skipTypedValues(secrets map[string]string) map[string]string {
	kept, sk := pqvalue.Filter(secrets)
	if note := sk.Note(); note != "" {
		ui.Info("%s", note)
	}
	return kept
}
