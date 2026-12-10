package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/astr4liteEx/prosecheck/internal/testenv"
	"golang.org/x/sys/unix"
)

// A real terminal on stderr exercises the source-line renderer, while stdout
// remains a pipe carrying records. This is the sensitive path when terminal
// rendering moves to the shared package.
func TestCLITerminalMasksSecrets(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	bin := buildCLI(t)
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	const key = "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "secrets")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir(), "NO_COLOR=1", "TERM=xterm-256color")
	cmd.Stdin = strings.NewReader("Log \x1b[31m api_key = \"" + key + "\".\n")
	var stdout bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, slave
	runErr := cmd.Run()
	if err := slave.Close(); err != nil {
		t.Fatal(err)
	}
	stderr, readErr := io.ReadAll(master)
	// Linux reports EIO, rather than EOF, after the last slave closes.
	if readErr != nil && !errors.Is(readErr, unix.EIO) {
		t.Fatal(readErr)
	}
	if ctx.Err() != nil {
		t.Fatalf("prosecheck secrets: %v", ctx.Err())
	}
	if strings.Contains(stdout.String()+string(stderr), key) {
		t.Fatal("terminal or record output printed the secret")
	}
	if exit, ok := runErr.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("prosecheck secrets: %v\nstdout: %s\nstderr: %s", runErr, stdout.String(), stderr)
	}
	if !strings.Contains(stdout.String(), `"rule":"secrets/generic-api-key"`) {
		t.Errorf("no secret problem record: %s", stdout.String())
	}
	if !strings.Contains(string(stderr), "error[secrets/generic-api-key]") ||
		!strings.Contains(string(stderr), strings.Repeat("*", len(key))) {
		t.Errorf("terminal diagnostic missing rule or masked source: %s", stderr)
	}
	// NO_COLOR still permits bold and faint; the input's red-colour
	// sequence itself must be escaped, not sent to the terminal.
	if bytes.Contains(stderr, []byte("\x1b[31m")) || !bytes.Contains(stderr, []byte(`\x1b[31m`)) {
		t.Errorf("terminal control character not escaped: %q", stderr)
	}
}
