package cli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/settings"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
	"github.com/katbyte/pbs-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	toolName = "pbs-mcp"
	// envPrefix starts every environment variable the tool reads: PBS_SERVER for --server
	envPrefix = "PBS"
)

// FlagData is every setting the tool takes. The command line fills what was typed, and load the rest from the environment and the settings file.
type FlagData struct {
	Server               string
	Token                string
	TokenFile            string
	Fingerprint          string
	CAFile               string
	SkipCertificateCheck bool

	// Tools is which tools a session gets and Serve is how the server is reached: the settings every server shares, declared by go-kt
	Tools registry.Selection
	Serve server.Options

	// flags holds every setting, and from says where one not typed comes from
	flags *pflag.FlagSet
	from  settings.From
}

func configureFlags(root *cobra.Command) *FlagData {
	pflags := root.PersistentFlags()
	f := &FlagData{Serve: server.Options{Name: toolName, EnvPrefix: envPrefix}, flags: pflags, from: settings.From{Prefix: envPrefix, File: "." + toolName}}

	pflags.StringVarP(&f.Server, "server", "s", "", "the Proxmox Backup Server's address, e.g. pbs.example.net or https://pbs.example.net:8007 (https and port 8007 unless given)")
	pflags.StringVarP(&f.Token, "token", "t", "", "the API token as the server shows it when made, user@realm!name:secret (consider exporting to PBS_TOKEN instead)")
	pflags.StringVar(&f.TokenFile, "token-file", "", "a file holding the API token, in place of --token")
	pflags.StringVar(&f.Fingerprint, "fingerprint", "", "the SHA-256 fingerprint of the server's certificate, as its dashboard shows it: only a server showing that certificate is spoken to")
	pflags.StringVar(&f.CAFile, "ca-file", "", "a PEM file of the authority that signed the server's certificate, for a server given one made out to its name")
	pflags.BoolVar(&f.SkipCertificateCheck, "skip-certificate-check", false, "take whatever certificate the server shows: nothing then says it is the server that answers, and the token is sent all the same")

	registry.Flags(pflags, &f.Tools, "groups of tools to register: all, "+strings.Join(tools.ToolsetOrder, ", ")+" (core and audit by default; core is always included), or a resource family like task")
	server.Flags(pflags, &f.Serve)
	settings.Flags(pflags, f.from)

	return f
}

// load fills every setting not typed on the command line from the environment, or else from the settings file. A command that reads a setting
// calls it first; one that reads none, as version, still runs beside a settings file that is wrong. A setting that is wrong is said alone, with no
// list of every flag after it.
func (f *FlagData) load(cmd *cobra.Command) error {
	if err := settings.Load(f.flags, f.from); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	return nil
}

// connection fills the settings, and refuses to start a command that talks to a server without an address and a token, before anything is sent.
func (f *FlagData) connection(cmd *cobra.Command) error {
	if err := f.load(cmd); err != nil {
		return err
	}

	if f.Server == "" {
		return errors.New("server parameter can't be empty")
	}
	if f.Token == "" && f.TokenFile == "" {
		return errors.New("token parameter can't be empty (or give token-file)")
	}

	return nil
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

// NewClient is a client for the configured server, which says what it does in the process's log at the level --log sets, with the token hidden.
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
// load, so the default set is not added to it. Beside --toolsets it adds its tools to the sets. A session only reads unless --enable-write says
// otherwise.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if err := f.Tools.Check(envPrefix); err != nil {
		return tools.Options{}, err
	}
	sel := f.Tools.WithDefaultSets(DefaultToolsets...)

	return tools.Options{
		EnableWrite:  sel.EnableWrite,
		EnableDelete: sel.EnableDelete,
		Ask:          sel.Ask,
		Toolsets:     sel.Toolsets,
		Allow:        sel.Allow,
		Deny:         sel.Deny,
	}, nil
}
