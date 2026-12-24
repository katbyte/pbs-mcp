// Package testenv is what the two live suites share: the throwaway Proxmox Backup Server .scripts/testenv.sh started for them, the tokens furnish.sh
// made on it, and the names of what it put there. The SDK suite (acceptance/pbs) drives the client in sdk/pbs, and the tool suite (acceptance/tools)
// drives the tools over MCP.
//
// A suite runs only against that server: the container the script named must be running and answering at the address given, and the server must
// show the certificate whose fingerprint the script read inside it. A real server is never reached by mistake.
package testenv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/test/env"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// NotConfigured is why a live test skips when the environment names no server.
const NotConfigured = `PBS_TEST_SERVER and PBS_TEST_TOKEN are not set: run "make testacc", or eval "$(.scripts/testenv.sh up)" first`

// What furnish.sh puts on the server, by the names the tests look for.
const (
	// Backups is the datastore with most in it: guests, a namespace, a damaged backup, and the jobs.
	Backups = "backups"
	// Archive is where the sync job copies to, with an old backup of its own and a prune job turned off.
	Archive = "archive"
	// Spare is read-only for maintenance, and Parked offline.
	Spare  = "spare"
	Parked = "parked"
	// Lab is the namespace in Backups.
	Lab = "lab"

	// VerifyAll finds the damaged backup, and VerifyLab, of the lab alone with no namespace below it, finds nothing wrong.
	VerifyAll = "verify-all"
	VerifyLab = "verify-lab"
	// PruneDaily runs, and PruneArchive is turned off.
	PruneDaily   = "prune-daily"
	PruneArchive = "prune-archive"
	// CopyToArchive copies within the server, and CopyOffsite fails, from a remote that is not there.
	CopyToArchive = "copy-to-archive"
	CopyOffsite   = "copy-offsite"
	// Offsite is the remote that is not there.
	Offsite = "offsite"
	// TapeDrive is a virtual tape drive, whose tapes are files, and TapePool a media pool to write to it.
	TapeDrive = "vtape"
	TapePool  = "pool-lab"

	// Admin is the token that may do everything, Reader the one that may only look, and Writer the one the backups were taken with.
	Admin  = "admin@pbs!mcp"
	Reader = "audit@pbs!reader"
	Writer = "writer@pbs!backup"
)

// environment is what .scripts/testenv.sh writes, every variable of which begins PBS_TEST_: the server's own settings, PBS_SERVER and the rest,
// are left alone, so a shell set up to use a real server never sends a test there.
var environment = env.New("PBS")

// Configured reports whether the environment names a server and a token for it.
func Configured() bool {
	return environment.Get("TEST_SERVER") != "" && environment.Get("TEST_TOKEN") != ""
}

// World is the server under test.
type World struct {
	// URL is where it answers, and Fingerprint its certificate's.
	URL, Fingerprint string
	// Container is the Docker container it runs in.
	Container string
	// AdminToken may do everything, and ReadToken may only look, with the grants docs/connecting.md gives one.
	AdminToken, ReadToken string
	// Admin and Reader are clients with each token.
	Admin, Reader *pbs.Client
}

// Open checks the environment names the throwaway server, and connects to it with each token.
func Open(ctx context.Context, opts ...client.Option) (*World, error) {
	w := &World{
		URL:         environment.Get("TEST_SERVER"),
		Fingerprint: environment.Get("TEST_FINGERPRINT"),
		Container:   environment.Get("TEST_CONTAINER"),
		AdminToken:  environment.Get("TEST_TOKEN"),
		ReadToken:   environment.Get("TEST_READ_TOKEN"),
	}
	if w.Fingerprint == "" || w.Container == "" || w.ReadToken == "" {
		return nil, errors.New("PBS_TEST_FINGERPRINT, PBS_TEST_CONTAINER and PBS_TEST_READ_TOKEN are not all set: start the server with .scripts/testenv.sh up")
	}
	if err := w.throwaway(ctx); err != nil {
		return nil, err
	}

	var err error
	if w.Admin, err = w.Client(w.AdminToken, opts...); err != nil {
		return nil, err
	}
	if w.Reader, err = w.Client(w.ReadToken, opts...); err != nil {
		return nil, err
	}
	if _, err := w.Reader.GetVersion(ctx); err != nil {
		return nil, fmt.Errorf("asking the server its version: %w", err)
	}

	return w, nil
}

// Client is a client for the server with a token, held to its certificate.
func (w *World) Client(token string, opts ...client.Option) (*pbs.Client, error) {
	trust, err := httpc.Certificate{Fingerprint: w.Fingerprint}.TLS()
	if err != nil {
		return nil, err
	}

	return pbs.Connect(w.URL, token, append([]client.Option{client.WithTLS(trust)}, opts...)...)
}

// throwaway checks the server is the one .scripts/testenv.sh started: on this machine, and published by the container it named.
func (w *World) throwaway(ctx context.Context) error {
	u, err := url.Parse(w.URL)
	if err != nil {
		return fmt.Errorf("PBS_TEST_SERVER %q does not read: %w", w.URL, err)
	}
	if host := u.Hostname(); host != "127.0.0.1" && host != "localhost" {
		return fmt.Errorf("PBS_TEST_SERVER is %s: the live tests run only against the server .scripts/testenv.sh starts on this machine", host)
	}

	out, err := exec.CommandContext(ctx, "docker", "port", w.Container, "8007/tcp").Output() //nolint:gosec // G204: the container the tests were told to use
	if err != nil {
		return fmt.Errorf("the container %s is not running a server: %w", w.Container, err)
	}
	for line := range strings.Lines(string(out)) {
		if strings.HasSuffix(strings.TrimSpace(line), ":"+u.Port()) {
			return nil
		}
	}

	return fmt.Errorf("the container %s publishes its server at %s, not at %s", w.Container, strings.TrimSpace(string(out)), u.Host)
}

// Exec runs a command in the server's container, for what no API does: making a backup, damaging one.
func (w *World) Exec(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", append([]string{"exec", w.Container}, args...)...).CombinedOutput() //nolint:gosec // G204: the tests' own commands, in their own container
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, out)
	}

	return string(out), nil
}

// Backup takes a small backup of a made-up host as the admin token, in a datastore and a namespace ("" for its top level), so a test has one of its
// own to change. The token's secret reaches the client in the container by name, not on a command line.
func (w *World) Backup(ctx context.Context, store, ns, host string) error {
	return w.BackupAs(ctx, w.AdminToken, store, ns, host)
}

// BackupAs is Backup as another token, given whole as user@realm!name:secret: what a backup client signs in with.
func (w *World) BackupAs(ctx context.Context, token, store, ns, host string) error {
	id, secret, _ := strings.Cut(token, ":")
	script := `set -e; d=$(mktemp -d); head -c 4096 /dev/urandom > "$d/data"; proxmox-backup-client backup "root.pxar:$d" --backup-type host --backup-id "$1" ${2:+--ns "$2"} >&2; rm -r "$d"`

	// a backup is timed to the second, and one no later than its group's last is refused: on a fast machine the next can follow within the second
	var out []byte
	var err error
	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("taking a backup of host/%s in %s: %w", host, store, ctx.Err())
			case <-time.After(time.Second):
			}
		}

		cmd := exec.CommandContext(ctx, "docker", "exec", "-e", "PBS_PASSWORD", "-e", "PBS_FINGERPRINT", "-e", "PBS_REPOSITORY", w.Container, "sh", "-c", script, "backup", host, ns) //nolint:gosec // G204: docker, run with the arguments this package wrote
		cmd.Env = append(os.Environ(), "PBS_PASSWORD="+secret, "PBS_FINGERPRINT="+w.Fingerprint, "PBS_REPOSITORY="+id+"@localhost:"+store)
		if out, err = cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "older than last backup") {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("taking a backup of host/%s in %s: %w: %s", host, store, err, out)
	}

	return nil
}

// Hook is a place on this machine the server can send to, as a webhook: URL is the address the server knows it by, and Got what each request
// brought, its method and path then its body, one by one as they come.
type Hook struct {
	URL string
	Got chan string
}

// Listen starts a Hook, which stops when ctx ends. PBS_TEST_LISTEN is where on this machine the server's container reaches, as testenv.sh says.
func Listen(ctx context.Context) (*Hook, error) {
	l, err := new(net.ListenConfig).Listen(ctx, "tcp", net.JoinHostPort(cmp.Or(environment.Get("TEST_LISTEN"), "127.0.0.1"), "0"))
	if err != nil {
		return nil, fmt.Errorf("listening for the server: %w", err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return nil, fmt.Errorf("listening for the server: %s is not a TCP address", l.Addr())
	}
	// plain http: the hook is on this machine, reached from the server's container, and holds nothing worth hiding
	h := &Hook{URL: fmt.Sprintf("http://host.docker.internal:%d/", addr.Port), Got: make(chan string, 16)} //nolint:revive // unsecure-url-scheme: see above

	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		select {
		case h.Got <- r.Method + " " + r.URL.Path + "\n" + string(body):
		default:
		}
		rw.WriteHeader(http.StatusOK)
	})}
	go func() { _ = srv.Serve(l) }()
	context.AfterFunc(ctx, func() { _ = srv.Close() })

	return h, nil
}
