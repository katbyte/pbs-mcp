package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/pbs-mcp/sdk/pbstest"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// cmdTools is the command that lists what would be registered.
const cmdTools = "tools"

// isolate keeps a developer's own settings out of a run: with a real server configured in ~/.pbs-mcp or the environment, info would connect to it.
func isolate(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())

	// a variable set to nothing is one not set
	f := configureFlags(&cobra.Command{Use: toolName})
	f.flags.VisitAll(func(flag *pflag.Flag) { t.Setenv(f.from.EnvName(flag.Name), "") })
}

// run executes the command tree the binary builds, beside an empty home folder, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	return runAt(t, t.TempDir(), args...)
}

// runAt is run beside a home folder of the test's own, for one with a settings file in it.
func runAt(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()

	isolate(t, home)

	root := Make()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

// standIn is a stand-in server that answers info.
func standIn(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /version", `{"version":"4.2","release":"16","repoid":"0123abcd"}`)

	return srv
}

// secret is the part of the stand-in's token that must never be printed.
func secret() string {
	_, s, _ := strings.Cut(pbstest.Token, ":")

	return s
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{"info", "serve", cmdTools, "version"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "pbs-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "pbs-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to the server refuses to start without an address and a token, before anything is sent.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoNeedsAnAddressAndAToken(t *testing.T) {
	_, err := run(t, "info")
	if err == nil || !strings.Contains(err.Error(), "server") {
		t.Errorf("info with nothing configured = %v, want a complaint about server", err)
	}

	_, err = run(t, "info", "--server", testServer)
	if err == nil || !strings.Contains(err.Error(), "token") {
		t.Errorf("info with no token = %v, want a complaint about token", err)
	}
}

// info is how someone finds out their settings are right, so it has to go the whole way: reach the server by the fingerprint it was given, send the
// token, and print what the server says it runs.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoPrintsTheVersionTheServerRuns(t *testing.T) {
	srv := standIn(t)

	out, err := run(t, "info", "--server", srv.URL, "--token", pbstest.Token, "--fingerprint", srv.Fingerprint())
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if want := "Proxmox Backup Server 4.2.16 at " + srv.URL + "\n"; out != want {
		t.Errorf("info printed %q, want %q", out, want)
	}
	if strings.Contains(out, secret()) {
		t.Errorf("info printed the token's secret: %q", out)
	}
}

// A server's certificate is its own, so the first run of info usually fails on it. The failure says which flags answer it; a certificate that is
// not the one named says so; a wrong token says it is the token; and none prints the secret.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoSaysWhatIsWrongWithTheCertificateOrTheToken(t *testing.T) {
	srv := standIn(t)

	_, err := run(t, "info", "--server", srv.URL, "--token", pbstest.Token)
	if err == nil || !strings.Contains(err.Error(), "--fingerprint") || strings.Contains(err.Error(), secret()) {
		t.Errorf("info with no fingerprint = %v, want the flags that answer it and no secret", err)
	}

	other := strings.Repeat("AB:", 31) + "AB"
	_, err = run(t, "info", "--server", srv.URL, "--token", pbstest.Token, "--fingerprint", other)
	if err == nil || !strings.Contains(err.Error(), "it is another server") || strings.Contains(err.Error(), secret()) {
		t.Errorf("info with another server's fingerprint = %v, want it to say the certificate is not the one named", err)
	}

	if _, err := run(t, "info", "--server", srv.URL, "--token", pbstest.Token, "--skip-certificate-check"); err != nil {
		t.Errorf("info with the check switched off: %v", err)
	}

	srv.Unauthorized()
	_, err = run(t, "info", "--server", srv.URL, "--token", pbstest.Token, "--fingerprint", srv.Fingerprint())
	if err == nil || !strings.Contains(err.Error(), "the API token was refused") || strings.Contains(err.Error(), secret()) {
		t.Errorf("info with a token the server refuses = %v, want it to say the token was refused without quoting it", err)
	}
}

// The token can come from a file, as a secret is handed to a container, but not from a file and a flag at once; the certificate can be trusted by
// who signed it.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoTakesTheTokenFromAFileAndTheCertificateFromItsSigner(t *testing.T) {
	srv := standIn(t)
	dir := t.TempDir()
	tokenFile, caFile := filepath.Join(dir, "token"), filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(tokenFile, []byte(pbstest.Token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caFile, srv.CertificatePEM(), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "info", "--server", srv.URL, "--token-file", tokenFile, "--ca-file", caFile)
	if err != nil || !strings.HasPrefix(out, "Proxmox Backup Server 4.2.16 at ") {
		t.Errorf("info with a token file and the signer's certificate = %q, %v", out, err)
	}

	_, err = run(t, "info", "--server", srv.URL, "--token", pbstest.Token, "--token-file", tokenFile, "--ca-file", caFile)
	if err == nil || !strings.Contains(err.Error(), "given twice") {
		t.Errorf("info with the token given twice = %v, want it refused", err)
	}
}

// Every command that reads a setting reads the settings file in the home folder, and none reads one in the folder it is started in. A name in
// the file that is no setting stops each of them, said alone; version reads no setting, so it still runs.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestEveryCommandReadsTheSettingsFile(t *testing.T) {
	srv := standIn(t)

	home := t.TempDir()
	write(t, home, ".pbs-mcp", "SERVER="+srv.URL+"\nTOKEN='"+pbstest.Token+"'\nFINGERPRINT="+srv.Fingerprint()+"\nTOOLSETS=tape\n")
	if out, err := runAt(t, home, "info"); err != nil || !strings.HasPrefix(out, "Proxmox Backup Server 4.2.16 at ") {
		t.Errorf("info beside a settings file = %q, %v", out, err)
	}
	out, err := runAt(t, home, cmdTools, "-q")
	if listed := strings.Fields(out); err != nil || !slices.Contains(listed, "tape_drive_list") || slices.Contains(listed, "audit_all") {
		t.Errorf("tools beside a file naming the tape set listed %v, %v", listed, err)
	}

	// a file in the folder the tool is started in is not read: runAt starts it in an empty one, so write one there
	isolate(t, t.TempDir())
	write(t, ".", ".pbs-mcp", "TOOLSETS=tape\n")
	root := Make()
	var here bytes.Buffer
	root.SetOut(&here)
	root.SetArgs([]string{cmdTools, "-q"})
	if err := root.Execute(); err != nil || slices.Contains(strings.Fields(here.String()), "tape_drive_list") {
		t.Errorf("a settings file in the folder started in was read: %v\n%s", err, here.String())
	}

	wrong := t.TempDir()
	path := write(t, wrong, ".pbs-mcp", "SERVER="+testServer+"\nTOKEN="+testToken+"\nREAD_ONLY=true\n")
	for _, args := range [][]string{{cmdTools}, {"info"}, {"serve"}} {
		out, err := runAt(t, wrong, args...)
		if err == nil || !strings.Contains(err.Error(), "READ_ONLY in "+path+" names no setting") || strings.Contains(err.Error(), testToken) {
			t.Errorf("%v beside a file with a name that is no setting = %v, want the start stopped", args, err)
		}
		if strings.Contains(out, "Usage:") {
			t.Errorf("%v beside a wrong settings file lists every flag:\n%s", args, out)
		}
	}
	if out, err := runAt(t, wrong, "version"); err != nil || !strings.HasPrefix(out, "pbs-mcp ") {
		t.Errorf("version beside a wrong settings file = %q, %v", out, err)
	}
}
