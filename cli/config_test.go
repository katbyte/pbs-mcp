package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/pbs-mcp/tools"
	"github.com/spf13/cobra"
)

const (
	testServer = "pbs.example.net"
	testToken  = "audit@pbs!reader:6f0e2d4c-1a3b-4c5d-8e9f-a0b1c2d3e4f5"
	caPEM      = "/etc/pbs-ca.pem"
	allSets    = "all"
	taskGlob   = "task_*"
	runGlob    = "*_run"
	flagServer = "--server"
)

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home.
// Reading the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	err := f.load(root)

	return f, err
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, for this tool's own settings and the ones every server shares.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, ".pbs-mcp", "SERVER=from-file\nTOKEN='"+testToken+"'\nca-file="+caPEM+"\nPBS_SKIP_CERTIFICATE_CHECK=true\nENABLE_WRITE=true\nTOOLSETS=jobs, tape\nLISTEN=:1\nAUTH_TOKEN=from-file\n")

	f, err := load(t, home, map[string]string{"PBS_SERVER": "another-server", "PBS_TOKEN_FILE": "/run/secrets/pbs", "PBS_FINGERPRINT": "AB:CD", "PBS_AUTH_TOKEN": "from-env", "PBS_ENABLE_DELETE": "true", "PBS_DENY_TOOLS": runGlob}, flagServer, testServer, "--allow-tools", taskGlob) //nolint:gosec // G101: the names of settings and made-up values, no credential of anything real
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != testServer || f.Token != testToken || f.TokenFile != "/run/secrets/pbs" || f.Fingerprint != "AB:CD" || f.CAFile != caPEM || !f.SkipCertificateCheck {
		t.Errorf("this tool's settings = %+v", f)
	}
	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || f.Tools.Ask || !slices.Equal(f.Tools.Toolsets, []string{"jobs", "tape"}) || !slices.Equal(f.Tools.Allow, []string{taskGlob}) || !slices.Equal(f.Tools.Deny, []string{runGlob}) {
		t.Errorf("which tools = %+v", f.Tools)
	}
	if f.Serve.Listen != ":1" || f.Serve.AuthToken != "from-env" || f.Serve.AllowNoAuth || f.Serve.Name != toolName || f.Serve.EnvPrefix != envPrefix {
		t.Errorf("how it serves = %+v", f.Serve)
	}
}

// With no settings file and nothing in the environment, nothing is set: the tool only reads, over stdio. Proxmox's own backup client keeps its
// settings behind the same prefix, and they are left alone.
func TestNothingIsSetByDefault(t *testing.T) {
	t.Parallel()

	f, err := load(t, t.TempDir(), map[string]string{"PBS_REPOSITORY": "backup@pbs@" + testServer + ":store", "PBS_PASSWORD": "not-ours"})
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != "" || f.Token != "" || f.TokenFile != "" || f.SkipCertificateCheck || f.Tools.EnableWrite || f.Tools.EnableDelete || f.Tools.Ask || f.Serve.Listen != "" || f.Serve.AllowNoAuth {
		t.Errorf("flags = %+v, want nothing set", f)
	}
}

// --config names a settings file to read in place of the one in home, and a name in either that is no setting stops the start. --read-only was
// a setting once: a file that still holds it is told so, and not quietly left to do nothing.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, ".pbs-mcp", "SERVER=from-home\nTOKEN="+testToken+"\n")
	named := write(t, elsewhere, "work", "SERVER=from-named\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"PBS_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Server != "from-named" || f.Token != "" {
			t.Errorf("a file named by %s: server %q, token set %t, %v; want the named file alone", name, f.Server, f.Token != "", err)
		}
	}

	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "API_TOKEN": "API_TOKEN=" + testToken + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, ".pbs-mcp", body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), testToken) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}
}

// The binary registers core and the audits unless told otherwise, with nothing that changes anything, and an allow list given with no toolsets
// chooses from every tool.
func TestToolOptions(t *testing.T) {
	t.Parallel()

	options := func(args ...string) (tools.Options, error) {
		f, err := load(t, t.TempDir(), nil, args...)
		if err != nil {
			t.Fatalf("load with %v: %v", args, err)
		}

		return f.ToolOptions()
	}

	opts, err := options()
	if err != nil || !slices.Equal(opts.Toolsets, DefaultToolsets) || !slices.Equal(DefaultToolsets, []string{"core", "audit"}) || opts.EnableWrite || opts.EnableDelete || opts.Ask || len(opts.Allow) != 0 {
		t.Errorf("with nothing asked for = %+v, %v", opts, err)
	}

	opts, err = options("--allow-tools", taskGlob)
	if err != nil || len(opts.Toolsets) != 0 || !slices.Equal(opts.Allow, []string{taskGlob}) {
		t.Errorf("an allow list alone = %+v, %v, want it to choose from every tool", opts, err)
	}

	opts, err = options("--toolsets", "jobs,all", "--allow-tools", taskGlob, "--deny-tools", runGlob, "--enable-write", "--enable-delete", "--ask")
	if err != nil || !slices.Equal(opts.Toolsets, []string{"jobs", allSets}) || !slices.Equal(opts.Allow, []string{taskGlob}) || !slices.Equal(opts.Deny, []string{runGlob}) || !opts.EnableWrite || !opts.EnableDelete || !opts.Ask {
		t.Errorf("everything asked for = %+v, %v", opts, err)
	}

	// deletes and asking are changes, so each is refused with writes off, naming this tool's variable
	for _, alone := range []string{"--enable-delete", "--ask"} {
		if _, err := options(alone); err == nil || !strings.Contains(err.Error(), alone+" needs --enable-write (PBS_ENABLE_WRITE=true)") {
			t.Errorf("%s with writes off = %v", alone, err)
		}
	}
}

// NewClient is where a missing address or token, an address that is not the web and a certificate file that is not there are caught, before anything
// is sent.
func TestAClientThatCannotWorkIsRefusedBeforeAnythingIsSent(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		why string
		f   *FlagData
	}{
		{"no server", &FlagData{Token: testToken}},
		{"no token", &FlagData{Server: testServer}},
		{"an address that is not the web", &FlagData{Server: "ftp://" + testServer, Token: testToken}},
		{"a token with no secret", &FlagData{Server: testServer, Token: "audit@pbs!reader"}},
		{"a certificate authority file that is not there", &FlagData{Server: testServer, Token: testToken, CAFile: "no-such-file.pem"}},
		{"a fingerprint that is not one", &FlagData{Server: testServer, Token: testToken, Fingerprint: "nope"}},
		{"a token file that is not there", &FlagData{Server: testServer, TokenFile: "no-such-file"}},
	} {
		if _, err := c.f.NewClient(); err == nil {
			t.Errorf("a client with %s was made", c.why)
		}
	}

	for _, f := range []*FlagData{
		{Server: testServer, Token: testToken},
		{Server: "https://" + testServer + ":8007", Token: "PBSAPIToken=" + testToken, Fingerprint: "AB:" + "CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89"},
		{Server: testServer, Token: testToken, SkipCertificateCheck: true},
	} {
		if _, err := f.NewClient(); err != nil {
			t.Errorf("a complete configuration was refused: %v", err)
		}
	}
}
