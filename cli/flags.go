package cli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/katbyte/pbs-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type FlagData struct {
	Server               string `mapstructure:"server"`
	Token                string `mapstructure:"token"`
	TokenFile            string `mapstructure:"token-file"`
	Fingerprint          string `mapstructure:"fingerprint"`
	CAFile               string `mapstructure:"ca-file"`
	SkipCertificateCheck bool   `mapstructure:"skip-certificate-check"`

	ReadOnly     bool     `mapstructure:"read-only"`
	EnableWrite  bool     `mapstructure:"enable-write"`
	EnableDelete bool     `mapstructure:"enable-delete"`
	Ask          bool     `mapstructure:"ask"`
	Toolsets     []string `mapstructure:"toolsets"`
	AllowTools   []string `mapstructure:"allow-tools"`
	DenyTools    []string `mapstructure:"deny-tools"`
	Listen       string   `mapstructure:"listen"`
	AuthToken    string   `mapstructure:"auth-token"`
	AllowNoAuth  bool     `mapstructure:"allow-no-auth"`
}

// configName is the settings file read from $HOME and from the working directory.
const configName = ".pbs-mcp"

// envNames binds each flag to its environment variable.
var envNames = map[string]string{ //nolint:gosec // G101: these are the names of settings, not what they are set to
	"server":                 "PBS_SERVER",
	"token":                  "PBS_TOKEN",
	"token-file":             "PBS_TOKEN_FILE",
	"fingerprint":            "PBS_FINGERPRINT",
	"ca-file":                "PBS_CA_FILE",
	"skip-certificate-check": "PBS_SKIP_CERTIFICATE_CHECK",
	"read-only":              "PBS_READ_ONLY",
	"enable-write":           "PBS_ENABLE_WRITE",
	"enable-delete":          "PBS_ENABLE_DELETE",
	"ask":                    "PBS_ASK",
	"toolsets":               "PBS_TOOLSETS",
	"allow-tools":            "PBS_ALLOW_TOOLS",
	"deny-tools":             "PBS_DENY_TOOLS",
	"listen":                 "PBS_LISTEN",
	"auth-token":             "PBS_AUTH_TOKEN",
	"allow-no-auth":          "PBS_ALLOW_NO_AUTH",
}

func configureFlags(root *cobra.Command) error {
	pflags := root.PersistentFlags()

	pflags.StringP("server", "s", "", "the Proxmox Backup Server's address, e.g. pbs.example.net or https://pbs.example.net:8007 (https and port 8007 unless given)")
	pflags.StringP("token", "t", "", "the API token as the server shows it when made, user@realm!name:secret (consider exporting to PBS_TOKEN instead)")
	pflags.String("token-file", "", "a file holding the API token, in place of --token")
	pflags.String("fingerprint", "", "the SHA-256 fingerprint of the server's certificate, as its dashboard shows it: only a server showing that certificate is spoken to")
	pflags.String("ca-file", "", "a PEM file of the authority that signed the server's certificate, for a server given one made out to its name")
	pflags.Bool("skip-certificate-check", false, "take whatever certificate the server shows: nothing then says it is the server that answers, and the token is sent all the same")

	pflags.Bool("enable-write", false, "register the tools that change something; without it every tool only reads")
	pflags.Bool("enable-delete", false, "register the tools that delete as well; needs --enable-write")
	pflags.Bool("ask", false, "ask the person at the client before each call of a tool --enable-write or --enable-delete registers; needs --enable-write")
	pflags.Bool("read-only", false, "register only tools that never change anything: the default, said out loud, and refused beside --enable-write or --ask")
	pflags.StringSlice("toolsets", nil, "groups of tools to register: all, "+strings.Join(tools.ToolsetOrder, ", ")+" (core and audit by default; core is always included), or a resource family like task")
	pflags.StringSlice("allow-tools", nil, "tools to register by name, prefix globs like task_*, or the essential preset: added to the --toolsets given, or with no --toolsets the only tools registered")
	pflags.StringSlice("deny-tools", nil, "never register these tools: names or prefix globs like *_run; it is how a toolset is narrowed")
	pflags.String("listen", "", "serve MCP over HTTP on this address (e.g. :8080) instead of stdio")
	pflags.String("auth-token", "", "bearer token required on the HTTP endpoint (consider exporting to PBS_AUTH_TOKEN instead)")
	pflags.Bool("allow-no-auth", false, "serve HTTP with no bearer token: anyone who can reach the port can use every tool")

	for name, env := range envNames {
		if err := viper.BindPFlag(name, pflags.Lookup(name)); err != nil {
			return fmt.Errorf("error binding '%s' flag: %w", name, err)
		}

		if err := viper.BindEnv(name, env); err != nil {
			return fmt.Errorf("error binding '%s' to env '%s' : %w", name, env, err)
		}
	}

	readConfigFiles()

	// a config file spells a setting the way the environment does, with or without the prefix - TOKEN_FILE or PBS_TOKEN_FILE for --token-file - and
	// viper only matches a key spelled as the flag is, so every two-word setting would be ignored. Carried across as defaults, they still lose to a
	// flag or the environment.
	for name, env := range envNames {
		for _, alt := range []string{strings.ReplaceAll(name, "-", "_"), strings.ToLower(env)} {
			if alt != name && viper.InConfig(alt) {
				viper.SetDefault(name, viper.Get(alt))

				break
			}
		}
	}

	return nil
}

// readConfigFiles reads ~/.pbs-mcp and then ./.pbs-mcp over it, setting by setting: the home file holds the usual settings and a project's file
// changes the ones it names. viper on its own reads only the first file it finds, so a project file that set one thing would lose the address and
// token from home.
func readConfigFiles() {
	viper.SetConfigType("env")

	var files []string
	if home, err := os.UserHomeDir(); err == nil {
		files = append(files, filepath.Join(home, configName))
	}
	if wd, err := os.Getwd(); err == nil && (len(files) == 0 || filepath.Join(wd, configName) != files[0]) {
		files = append(files, filepath.Join(wd, configName))
	}

	read := false
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		viper.SetConfigFile(f)
		merge := viper.ReadInConfig
		if read {
			merge = viper.MergeInConfig
		}
		if err := merge(); err != nil {
			clog.Log.Errorf("Error reading config file %s: %s", f, unquoted(err))

			continue
		}
		read = true
	}
}

// GetFlags returns the fully populated FlagData. It is read from viper, not from the flags themselves, because the flags hold only what was typed on
// the command line and viper lays the environment and the config file over that.
func GetFlags() *FlagData {
	var f FlagData
	if err := viper.Unmarshal(&f); err != nil {
		clog.Log.Fatalf("failed to unmarshal configuration: %v", err)
	}

	return &f
}

// token is the API token, from --token or the file --token-file names.
func (f *FlagData) token() (string, error) {
	if f.TokenFile == "" {
		return f.Token, nil
	}
	if f.Token != "" {
		return "", errors.New("the API token is given twice, as token and as token-file: give one")
	}

	text, err := os.ReadFile(f.TokenFile)
	if err != nil {
		return "", fmt.Errorf("reading the API token file: %w", err)
	}

	return strings.TrimSpace(string(text)), nil
}

// NewClient is a client for the configured server, which says what it does in the process's log at the level PBS_LOG sets, with the token hidden.
// Nothing is sent until it is first called on.
func (f *FlagData) NewClient() (*pbs.Client, error) {
	token, err := f.token()
	if err != nil {
		return nil, err
	}

	trust, err := httpc.Certificate{Fingerprint: f.Fingerprint, CAFile: f.CAFile, SkipCheck: f.SkipCertificateCheck}.TLS()
	if err != nil {
		return nil, err
	}

	return pbs.Connect(f.Server, token, client.WithTLS(trust), client.WithLog(clog.Log))
}

// hinted is a client's error with the flags that answer it added, where there are any: a person at a command line needs the names of the flags.
func hinted(err error) error {
	_, otherName := errors.AsType[x509.HostnameError](err)
	_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)

	switch {
	case otherName, untrusted:
		return fmt.Errorf("%w (--fingerprint, as the server's dashboard shows it, or --ca-file or --skip-certificate-check)", err)
	default:
		return err
	}
}

// DefaultToolsets is what the binary registers when neither --toolsets nor --allow-tools is given: enough to know which server this is, what it
// holds and what it has been doing, and the audits that find what is wrong with it; nothing that writes. Every tool's definition is spent from a
// client's context before a question is asked, so the rest is asked for with --toolsets, or --toolsets all for everything.
var DefaultToolsets = []string{"core", "audit"}

// ToolOptions maps the flags onto the tool registration options. An allow list with no --toolsets is the whole choice: it already says which tools to
// load, so the default set is not added to it. Beside --toolsets it adds its tools to the sets.
//
// A session only reads unless --enable-write says otherwise. --read-only is taken because the other katbyte MCP servers are started with it,
// and here says what is already so: beside either of those it is a contradiction, and refused.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	switch {
	case f.ReadOnly && f.EnableWrite:
		return tools.Options{}, errors.New("--read-only and --enable-write contradict each other: give one")
	case f.ReadOnly && f.Ask:
		return tools.Options{}, errors.New("--read-only and --ask contradict each other: --ask asks before each change, and --read-only registers none; give one")
	}
	sets := f.Toolsets
	if len(sets) == 0 && len(f.AllowTools) == 0 {
		sets = DefaultToolsets
	}

	return tools.Options{
		EnableWrite:  f.EnableWrite,
		EnableDelete: f.EnableDelete,
		Ask:          f.Ask,
		Toolsets:     sets,
		Allow:        f.AllowTools,
		Deny:         f.DenyTools,
	}, nil
}

// serveOptions is how this tool serves: stdio, or HTTP at --listen behind --auth-token, with the health probe a container asks outside the check.
func (f *FlagData) serveOptions() server.Options {
	return server.Options{
		Listen:      f.Listen,
		AuthToken:   f.AuthToken,
		AllowNoAuth: f.AllowNoAuth,
		Name:        "pbs-mcp",
		EnvPrefix:   "PBS",
	}
}

// aLine is how a config file's reader quotes a line it cannot read, which may be the one holding a token or a key.
var aLine = regexp.MustCompile("line `[^`]*`")

// unquoted is why a config file could not be read, without the line it could not read: the error says that line whole.
func unquoted(err error) string {
	said := err.Error()
	if !aLine.MatchString(said) {
		return said
	}

	return aLine.ReplaceAllString(said, "a line") + ": each line is NAME=value, a setting of two words written as the environment writes it, as TOKEN_FILE"
}
