package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"golang.org/x/term"
)

// Alternate screen: the terminal's second buffer. Whatever is drawn there is
// gone when the program switches back, and it never reaches the scrollback.
// QR codes that carry a secret (the token of `mobile link --with-token`) are
// shown this way, and only on a terminal (ledger "rc2 OTP" ruling:
// `otp --qr` will reuse showQROnAltScreen).
const (
	altScreenEnter = "\x1b[?1049h\x1b[2J\x1b[H"
	altScreenLeave = "\x1b[2J\x1b[H\x1b[?1049l"
)

// stdoutIsTerminal is a variable so tests can simulate a terminal.
var stdoutIsTerminal = func() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

// altScreenInput is where the "press Enter" answer is read from.
var altScreenInput io.Reader = os.Stdin

// errNeedTerminal refuses to draw a secret QR code where it could be
// captured: a pipe, a file, a CI log, a terminal-less session.
var errNeedTerminal = errors.New("this QR code contains a secret and is drawn on the terminal's alternate screen only: run it in a terminal (stdin and stdout must both be a TTY)")

// requireTerminal is nil only when stdin and stdout are both terminals.
func requireTerminal() error {
	if stdinIsTerminal() && stdoutIsTerminal() {
		return nil
	}
	return errNeedTerminal
}

// showQROnAltScreen switches w to the alternate screen, draws caption, the QR
// code of text and prompt, waits for Enter on altScreenInput (or Ctrl-C), and
// switches back, so nothing of the QR code is left in the scrollback. The
// caller checks requireTerminal first. plain as in writeQR.
func showQROnAltScreen(w io.Writer, text string, plain bool, caption []string, prompt string) error {
	if _, err := io.WriteString(w, altScreenEnter); err != nil {
		return err
	}
	// Always leave, also after an error or a panic, and blank the screen first
	// for terminals that ignore the alternate-screen switch.
	defer func() { _, _ = io.WriteString(w, altScreenLeave) }()

	for _, l := range caption {
		fmt.Fprintln(w, l)
	}
	fmt.Fprintln(w)
	if err := writeQR(w, text, plain); err != nil {
		return err
	}
	fmt.Fprintln(w)
	fmt.Fprint(w, prompt)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	done := make(chan struct{})
	go func() {
		_, _ = bufio.NewReader(altScreenInput).ReadString('\n') // Enter, or EOF
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-sig:
		return errors.New("interrupted")
	}
}
