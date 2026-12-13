package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/iluxav/nvolt/internal/ui"
	"github.com/iluxav/nvolt/pkg/core/otp"
	"github.com/iluxav/nvolt/pkg/core/pqvalue"
	"github.com/spf13/cobra"
)

// iconChoice is the custom icon given with --icon, --image or --reset-icon
// (ledger: custom icons per OTP entry). One choice replaces the entry's
// custom icon as a whole.
type iconChoice struct {
	icon  string // icon= reference
	image []byte // checked PNG
	reset bool
}

func (c iconChoice) set() bool { return c.icon != "" || c.image != nil || c.reset }

// apply puts the choice into k.
func (c iconChoice) apply(k *otp.Key) {
	switch {
	case c.reset:
		k.Icon, k.Image = "", nil
	case c.icon != "":
		k.Icon, k.Image = c.icon, nil
	case c.image != nil:
		k.Icon, k.Image = "", c.image
	}
}

func addIconFlags(c *cobra.Command) {
	c.Flags().String("icon", "", `Icon from an installed icon pack: "<pack uuid>/<filename>" or an issuer name`)
	c.Flags().String("image", "", "Own icon: a PNG file of at most 16 KB and 128 x 128 px, stored in the entry")
}

// iconFlags reads and checks the icon flags of c (the image file is read and
// checked here, before the vault is touched).
func iconFlags(c *cobra.Command) (iconChoice, error) {
	var ic iconChoice
	ic.icon, _ = c.Flags().GetString("icon")
	file, _ := c.Flags().GetString("image")
	if f := c.Flags().Lookup("reset-icon"); f != nil {
		ic.reset, _ = c.Flags().GetBool("reset-icon")
	}
	n := 0
	for _, b := range []bool{ic.icon != "" || c.Flags().Changed("icon"), file != "" || c.Flags().Changed("image"), ic.reset} {
		if b {
			n++
		}
	}
	if n > 1 {
		return ic, errors.New("give only one of --icon, --image and --reset-icon")
	}
	if c.Flags().Changed("icon") {
		if err := otp.CheckIcon(ic.icon); err != nil {
			return ic, fmt.Errorf("--icon: %w", err)
		}
	}
	if c.Flags().Changed("image") {
		b, err := readIconImage(file)
		if err != nil {
			return ic, err
		}
		ic.image = b
	}
	return ic, nil
}

// readIconImage reads an --image file: a regular local file, size checked
// before it is read, then otp.CheckImage (PNG header and pixel size before
// decoding). Never a URL.
func readIconImage(path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("--image: no file given")
	}
	if strings.Contains(path, "://") {
		return nil, errors.New("--image takes a local PNG file, never a URL (nothing is fetched)")
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("--image: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("--image: %s is not a regular file", path)
	}
	if fi.Size() > otp.MaxImageBytes {
		return nil, fmt.Errorf("--image: %s is larger than %d KB: scale it to %d x %d px first", path, otp.MaxImageBytes>>10, otp.MaxImageSide, otp.MaxImageSide)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("--image: %w", err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, otp.MaxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("--image: %w", err)
	}
	if err := otp.CheckImage(b); err != nil {
		return nil, fmt.Errorf("--image %s: %w", path, err)
	}
	return b, nil
}

// runOTPSetIcon changes the custom icon of the OTP entry key: read it from
// the environment it is written to (after the vault is up to date), change
// icon=/image=, store it again (signed in signed vaults).
func runOTPSetIcon(env, project, key string, ic iconChoice) error {
	var name string
	err := pushWith(env, project, false, func(t *pushTarget) (map[string]string, error) {
		there, err := t.exists(key)
		if err != nil {
			return nil, err
		}
		if !there {
			return nil, fmt.Errorf("secret %s not found in environment '%s'", key, env)
		}
		v, err := t.value(key)
		if err != nil {
			return nil, err
		}
		if !pqvalue.Is(v) && otp.IsURI(v) {
			// plain values are never changed (ruling: the user's own choice)
			return nil, fmt.Errorf("secret %s is a plain otpauth:// value, not an OTP entry: store it with pqvolt otp add %s --force first", key, key)
		}
		k, err := otpValue(map[string]string{key: v}, key, env)
		if err != nil {
			return nil, err
		}
		ic.apply(k)
		w, err := pqvalue.WrapOTP(k.URI())
		if err != nil {
			return nil, err
		}
		name = k.Name()
		return map[string]string{key: w}, nil
	})
	if err != nil {
		return err
	}
	what := "custom icon removed"
	switch {
	case ic.icon != "":
		what = "icon " + ic.icon
	case ic.image != nil:
		what = fmt.Sprintf("own image (%d bytes)", len(ic.image))
	}
	ui.Success("%s", fmt.Sprintf("OTP entry %s (%s): %s", key, name, what))
	return nil
}
