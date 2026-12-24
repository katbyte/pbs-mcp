package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/clog"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// viper is global, so none of these can run in parallel and each resets it.
const (
	testServer = "pbs.example.net"
	testToken  = "audit@pbs!reader:6f0e2d4c-1a3b-4c5d-8e9f-a0b1c2d3e4f5"
	binary     = "pbs-mcp"
	fromHome   = "from-home"
	caPEM      = "/etc/pbs-ca.pem"
	allSets    = "all"
)

// load drives the real flag wiring against a temporary home and working directory.
func load(t *testing.T, home, wd string) *FlagData {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("HOME", home)
	t.Chdir(wd)

	if err := configureFlags(&cobra.Command{Use: binary}); err != nil {
		t.Fatalf("configureFlags: %v", err)
	}

	return GetFlags()
}

func write(t *testing.T, dir, body string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, configName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// on is how a boolean is switched on from the environment.
const on = "true"

// A .pbs-mcp in the working directory is documented as per-project settings, which it only is if what it names wins over the one in $HOME, and what
// it leaves out still comes from there.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestAConfigFileInTheWorkingDirectoryWinsOverTheOneAtHome(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()

	t.Run("project wins over home", func(t *testing.T) {
		write(t, home, "SERVER="+fromHome+"\n")
		write(t, project, "SERVER=from-project\n")
		if got := load(t, home, project).Server; got != "from-project" {
			t.Errorf("server = %q, want the project config", got)
		}
	})

	t.Run("what the project leaves out comes from home", func(t *testing.T) {
		write(t, home, "SERVER=from-home\nTOKEN=from-home\n")
		write(t, project, "SERVER=from-project\n")
		if f := load(t, home, project); f.Server != "from-project" || f.Token != fromHome {
			t.Errorf("server = %q and token = %q, want the project's server and home's token", f.Server, f.Token)
		}
	})

	t.Run("home is used when there is no project config", func(t *testing.T) {
		if got := load(t, home, t.TempDir()).Server; got != fromHome {
			t.Errorf("server = %q, want the home config", got)
		}
	})

	t.Run("no config at all is not an error", func(t *testing.T) {
		if got := load(t, t.TempDir(), t.TempDir()).Server; got != "" {
			t.Errorf("server = %q, want empty", got)
		}
	})
}

// The environment beats a config file, so a container can override what is baked into an image.
func TestTheEnvironmentOverridesAConfigFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, "SERVER=from-home\nTOKEN=from-home\n")

	t.Setenv("PBS_SERVER", "from-env")
	f := load(t, home, t.TempDir())

	if f.Server != "from-env" {
		t.Errorf("server = %q, want the environment", f.Server)
	}
	// and a setting the environment did not set still comes from the file
	if f.Token != fromHome {
		t.Errorf("token = %q, want the config file", f.Token)
	}
}

// Every documented PBS_* variable has to reach its field; a typo in the binding map is invisible until someone sets the variable and nothing happens.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestEveryEnvironmentVariableReachesItsSetting(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		key, value string
		check      func(*FlagData) bool
	}{
		{"PBS_SERVER", testServer, func(f *FlagData) bool { return f.Server == testServer }},
		{"PBS_TOKEN", testToken, func(f *FlagData) bool { return f.Token == testToken }},
		{"PBS_TOKEN_FILE", "/run/secrets/pbs", func(f *FlagData) bool { return f.TokenFile == "/run/secrets/pbs" }},
		{"PBS_FINGERPRINT", "AB:CD", func(f *FlagData) bool { return f.Fingerprint == "AB:CD" }},
		{"PBS_CA_FILE", caPEM, func(f *FlagData) bool { return f.CAFile == caPEM }},
		{"PBS_SKIP_CERTIFICATE_CHECK", on, func(f *FlagData) bool { return f.SkipCertificateCheck }},
		{"PBS_READ_ONLY", on, func(f *FlagData) bool { return f.ReadOnly }},
		{"PBS_ENABLE_WRITE", on, func(f *FlagData) bool { return f.EnableWrite }},
		{"PBS_ENABLE_DELETE", on, func(f *FlagData) bool { return f.EnableDelete }},
		{"PBS_ASK", on, func(f *FlagData) bool { return f.Ask }},
		{"PBS_TOOLSETS", "core,all", func(f *FlagData) bool { return len(f.Toolsets) == 2 && f.Toolsets[1] == allSets }},
		{"PBS_ALLOW_TOOLS", "task_*", func(f *FlagData) bool { return len(f.AllowTools) == 1 && f.AllowTools[0] == "task_*" }},
		{"PBS_DENY_TOOLS", "*_run", func(f *FlagData) bool { return len(f.DenyTools) == 1 && f.DenyTools[0] == "*_run" }},
		{"PBS_LISTEN", ":8080", func(f *FlagData) bool { return f.Listen == ":8080" }},
		{"PBS_AUTH_TOKEN", "bearer", func(f *FlagData) bool { return f.AuthToken == "bearer" }},
		{"PBS_ALLOW_NO_AUTH", on, func(f *FlagData) bool { return f.AllowNoAuth }},
	}
	if len(cases) != len(envNames) {
		t.Errorf("%d variables are checked and %d are bound: check them all", len(cases), len(envNames))
	}
	for _, env := range cases {
		t.Setenv(env.key, env.value)
		if f := load(t, dir, dir); !env.check(f) {
			t.Errorf("%s=%s did not reach its field: %+v", env.key, env.value, f)
		}
		_ = os.Unsetenv(env.key)
	}
}

// A setting of two words is spelled in a config file the way the environment spells it, with or without the prefix. viper alone matches only the
// flag's spelling, which such a file cannot hold.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestATwoWordSettingInAConfigFileIsRead(t *testing.T) {
	home := t.TempDir()
	write(t, home, "CA_FILE="+caPEM+"\nPBS_ENABLE_WRITE=true\nDENY_TOOLS=*_run\nTOOLSETS=core\n")

	f := load(t, home, t.TempDir())
	if f.CAFile != caPEM || !f.EnableWrite || len(f.DenyTools) != 1 || len(f.Toolsets) != 1 || f.Toolsets[0] != "core" {
		t.Errorf("the config file was read as %+v", f)
	}
}

// A config file line that cannot be read is not logged as written, as it may hold the token: the log names the file and says how a line is written.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestABadConfigLineIsNotRepeated(t *testing.T) {
	const key = "audit@pbs!reader:0b1c2d3e-not-a-real-secret"

	var logged bytes.Buffer
	was := clog.Log.Out
	clog.Log.SetOutput(&logged)
	t.Cleanup(func() { clog.Log.SetOutput(was) })

	home := t.TempDir()
	write(t, home, "SERVER="+testServer+"\napi-token="+key+"\n")
	load(t, home, t.TempDir())

	if said := logged.String(); !strings.Contains(said, filepath.Join(home, configName)) || !strings.Contains(said, "each line is NAME=value") || strings.Contains(said, key) {
		t.Errorf("logged %q", said)
	}
}

// A session only reads unless it is told otherwise, and with no toolset asked for gets the default set; an allow list alone is the whole choice. Being
// told to only read and to write at once is refused.
func TestToolOptionsReadUntilToldOtherwiseAndRefuseAContradiction(t *testing.T) {
	t.Parallel()

	opts, err := (&FlagData{}).ToolOptions()
	if err != nil || opts.EnableWrite || opts.EnableDelete || !slices.Equal(opts.Toolsets, DefaultToolsets) {
		t.Errorf("with nothing said the options are %+v (%v)", opts, err)
	}
	if opts, _ = (&FlagData{AllowTools: []string{"server_info"}}).ToolOptions(); len(opts.Toolsets) != 0 {
		t.Errorf("an allow list alone also asked for the toolsets %v", opts.Toolsets)
	}
	if opts, _ = (&FlagData{EnableWrite: true, EnableDelete: true, Toolsets: []string{allSets}}).ToolOptions(); !opts.EnableWrite || !opts.EnableDelete || opts.Toolsets[0] != allSets {
		t.Errorf("writes, deletes and every toolset were asked for, and the options are %+v", opts)
	}
	if _, err = (&FlagData{ReadOnly: true, EnableWrite: true}).ToolOptions(); err == nil {
		t.Error("--read-only beside --enable-write was taken")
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
