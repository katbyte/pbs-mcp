//go:build acceptance

package pbs_test

// The server itself: its settings and time, its certificate given back to it, its package sources and lists, its console, and its subscription. What
// a server in a container cannot do, change its DNS or network, run services or use disks, is asked all the same and refused.

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

//nolint:paralleltest // the sweep reads the settings changed here
func TestTheServerIsLookedAfter(t *testing.T) {
	c := admin(t)
	ctx := t.Context()

	// its description, changed and put back, and its time zone set to what it is
	config, err := c.GetNodesByNodeConfig(ctx, pbs.Node)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutNodesByNodeConfig(ctx, pbs.Node, pbs.PutNodesByNodeConfigRequest{Description: changedBy}); err != nil {
		t.Error(err)
	} else if got, err := c.GetNodesByNodeConfig(ctx, pbs.Node); err != nil || strings.TrimSpace(got.Answer.Description) != changedBy {
		t.Errorf("the description changed = %+v, %v", got.Answer, err)
	}
	if _, err := c.PutNodesByNodeConfig(ctx, pbs.Node, pbs.PutNodesByNodeConfigRequest{Description: config.Answer.Description}); err != nil {
		t.Errorf("putting the description back: %v", err)
	}
	now, err := c.GetNodesByNodeTime(ctx, pbs.Node)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutNodesByNodeTime(ctx, pbs.Node, pbs.PutNodesByNodeTimeRequest{Timezone: now.Answer.Timezone}); err != nil {
		t.Errorf("setting the time zone: %v", err)
	}

	// its certificate and key given back to it, removed, and given back again: it answers with the one it loaded all along
	pem, err := world.Exec(ctx, "cat", "/etc/proxmox-backup/proxy.pem")
	if err != nil {
		t.Fatal(err)
	}
	key, err := world.Exec(ctx, "cat", "/etc/proxmox-backup/proxy.key")
	if err != nil {
		t.Fatal(err)
	}
	upload := func() {
		t.Helper()

		if got, err := c.PostNodesByNodeCertificatesCustom(ctx, pbs.Node, pbs.PostNodesByNodeCertificatesCustomRequest{Certificates: pem, Key: key, Force: new(true), Restart: new(false)}); err != nil || !slices.ContainsFunc(got.Answer, func(a pbs.PostNodesByNodeCertificatesCustomAnswer) bool {
			return strings.EqualFold(a.Fingerprint, world.Fingerprint)
		}) {
			t.Errorf("giving the server its certificate: %v", err)
		}
	}
	upload()
	if _, err := c.DeleteNodesByNodeCertificatesCustom(ctx, pbs.Node, pbs.DeleteNodesByNodeCertificatesCustomOptions{Restart: new(false)}); err != nil {
		t.Errorf("removing the certificate: %v", err)
	}
	upload()
	// one from an authority is ordered for the names the settings give, and the test server gives none: the order has nothing to do, and a renewal
	// needs an ACME account
	if got, err := c.PostNodesByNodeCertificatesAcmeCertificate(ctx, pbs.Node, pbs.PostNodesByNodeCertificatesAcmeCertificateRequest{}); err != nil || got.Answer == nil {
		t.Errorf("ordering a certificate started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "TASK OK") {
		t.Errorf("ordering a certificate for no names ended %q", end)
	}
	refused(t, "renewing a certificate with no ACME account", errOf(c.PutNodesByNodeCertificatesAcmeCertificate(ctx, pbs.Node, pbs.PutNodesByNodeCertificatesAcmeCertificateRequest{})), "acme")

	// a package source added, then turned off; the package lists refreshed from it
	if _, err := c.PutNodesByNodeAptRepositories(ctx, pbs.Node, pbs.PutNodesByNodeAptRepositoriesRequest{Handle: "test"}); err != nil {
		t.Fatalf("adding the test packages' source: %v", err)
	}
	path, index := testSource(t, c)
	if _, err := c.PostNodesByNodeAptRepositories(ctx, pbs.Node, pbs.PostNodesByNodeAptRepositoriesRequest{Path: path, Index: index, Enabled: new(false)}); err != nil {
		t.Errorf("turning the test packages' source off: %v", err)
	} else if again, _ := testSource(t, c); again != path {
		t.Errorf("the source moved to %s", again)
	}
	if got, err := c.PostNodesByNodeAptUpdate(ctx, pbs.Node, pbs.PostNodesByNodeAptUpdateRequest{Quiet: new(true)}); err != nil || got.Answer == nil {
		t.Errorf("refreshing the package lists started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); strings.Contains(end, "TASK ERROR") {
		t.Errorf("refreshing the package lists ended %q", end)
	}

	// its console: a terminal opened for the token, its ticket checked, and its task stopped
	term, err := c.PostNodesByNodeTermproxy(ctx, pbs.Node, pbs.PostNodesByNodeTermproxyRequest{})
	if err != nil || term.Answer == nil || term.Answer.Ticket == "" || term.Answer.Port == 0 {
		t.Fatalf("opening a terminal: %v", err)
	}
	if _, err := c.PostAccessVncticket(ctx, pbs.PostAccessVncticketRequest{Authid: term.Answer.User, Path: "/system", Privs: "Sys.Console", Port: term.Answer.Port, Vncticket: term.Answer.Ticket}); err != nil {
		t.Errorf("checking the terminal's ticket: %v", err)
	}
	// the terminal is a websocket, which a plain call does not open
	refused(t, "opening the terminal without a websocket", errOf(c.GetNodesByNodeVncwebsocket(ctx, pbs.Node, pbs.GetNodesByNodeVncwebsocketOptions{Port: &term.Answer.Port, Vncticket: term.Answer.Ticket})), "websocket")
	if _, err := c.DeleteNodesByNodeTasksByUpid(ctx, pbs.Node, term.Answer.Upid); err != nil {
		t.Errorf("closing the terminal: %v", err)
	}
	endOf(ctx, t, c, term.Answer.Upid)

	// a made-up key is turned away by Proxmox's shop, which the server asks, and removed again
	if _, err := c.PutNodesByNodeSubscription(ctx, pbs.Node, pbs.PutNodesByNodeSubscriptionRequest{Key: "pbsc-0123456789"}); err != nil {
		t.Errorf("setting a made-up key: %v", err)
	}
	if _, err := c.PostNodesByNodeSubscription(ctx, pbs.Node, pbs.PostNodesByNodeSubscriptionRequest{Force: new(true)}); err != nil {
		t.Errorf("checking the made-up key: %v", err)
	}
	if got, err := c.GetNodesByNodeSubscription(ctx, pbs.Node); err != nil || got.Answer.Status != "invalid" {
		t.Errorf("the made-up key = %+v, %v", got.Answer, err)
	}
	if _, err := c.DeleteNodesByNodeSubscription(ctx, pbs.Node); err != nil {
		t.Errorf("removing the made-up key: %v", err)
	}
}

// testSource is where the test packages' source is written: its file, and its place in it.
func testSource(t *testing.T, c *pbs.Client) (path string, index int64) {
	t.Helper()

	repos, err := c.GetNodesByNodeAptRepositories(t.Context(), pbs.Node)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range repos.Answer.Files {
		for i, r := range f.Repositories {
			if slices.Contains(r.Components, "pbstest") || slices.Contains(r.Components, "pbs-test") {
				return f.Path, int64(i)
			}
		}
	}
	t.Fatalf("no file holds the test packages' source: %+v", repos.Answer.Files)

	return "", 0
}

// What a server in a container cannot do: its DNS is the container's, no network tool or systemd runs there, and it has no disks of its own. sdz is
// a disk there is not; the container sees the machine's own, so a test never names one.
func TestWhatAContainerCannotDoIsRefused(t *testing.T) {
	t.Parallel()

	c := admin(t)
	ctx := t.Context()

	refused(t, "changing the DNS settings", errOf(c.PutNodesByNodeDns(ctx, pbs.Node, pbs.PutNodesByNodeDnsRequest{Search: "example.net"})), "Device or resource busy")

	refused(t, "adding a network interface as a token", errOf(c.PostNodesByNodeNetwork(ctx, pbs.Node, pbs.PostNodesByNodeNetworkRequest{Iface: "sdkbr0", Type: "bridge", Comments: madeBy})), "permission check failed")
	refused(t, "changing an interface there is not", errOf(c.PutNodesByNodeNetworkByIface(ctx, pbs.Node, "sdkbr0", pbs.PutNodesByNodeNetworkByIfaceRequest{Comments: changedBy})), "does not exist")
	refused(t, "removing an interface there is not", errOf(c.DeleteNodesByNodeNetworkByIface(ctx, pbs.Node, "sdkbr0")), "does not exist")
	if _, err := c.DeleteNodesByNodeNetwork(ctx, pbs.Node); err != nil {
		t.Errorf("throwing away network changes when there are none: %v", err)
	}
	refused(t, "applying the network settings", errOf(c.PutNodesByNodeNetwork(ctx, pbs.Node)), "ifupdown2 is not installed")

	// a service is started, stopped, restarted and reloaded by a task, which finds no systemd to ask
	for action, call := range map[string]func() (*string, error){
		"start": func() (*string, error) {
			res, err := c.PostNodesByNodeServicesByServiceStart(ctx, pbs.Node, "cron")

			return res.Answer, err
		},
		"stop": func() (*string, error) {
			res, err := c.PostNodesByNodeServicesByServiceStop(ctx, pbs.Node, "cron")

			return res.Answer, err
		},
		"restart": func() (*string, error) {
			res, err := c.PostNodesByNodeServicesByServiceRestart(ctx, pbs.Node, "cron")

			return res.Answer, err
		},
		"reload": func() (*string, error) {
			res, err := c.PostNodesByNodeServicesByServiceReload(ctx, pbs.Node, "cron")

			return res.Answer, err
		},
	} {
		if upid, err := call(); err != nil || upid == nil {
			t.Errorf("a %s of cron started no task: %v", action, err)
		} else if end := endOf(ctx, t, c, *upid); !strings.Contains(end, "systemctl") {
			t.Errorf("a %s of cron ended %q", action, end)
		}
	}

	refused(t, "making a folder on a disk there is not", errOf(c.PostNodesByNodeDisksDirectory(ctx, pbs.Node, pbs.PostNodesByNodeDisksDirectoryRequest{Disk: "sdz", Name: "sdk-disk"})), "failed to get disk usage info")
	refused(t, "removing a folder there is not", errOf(c.DeleteNodesByNodeDisksDirectoryByName(ctx, pbs.Node, "sdk-disk")), "No such file or directory")
	refused(t, "partitioning a disk there is not", errOf(c.PostNodesByNodeDisksInitgpt(ctx, pbs.Node, pbs.PostNodesByNodeDisksInitgptRequest{Disk: "sdz"})), "failed to get disk usage info")
	refused(t, "making a ZFS pool on a disk there is not", errOf(c.PostNodesByNodeDisksZfs(ctx, pbs.Node, pbs.PostNodesByNodeDisksZfsRequest{Devices: "sdz", Name: "sdkpool", Raidlevel: "single"})), "no such disk 'sdz'")
	refused(t, "the health of a disk there is not", errOf(c.GetNodesByNodeDisksSmart(ctx, pbs.Node, pbs.GetNodesByNodeDisksSmartOptions{Disk: "sdz"})), "No such device")
	refused(t, "a ZFS pool there is not", errOf(c.GetNodesByNodeDisksZfsByName(ctx, pbs.Node, "sdkpool")), "zpool")
	if got, err := c.PutNodesByNodeDisksWipedisk(ctx, pbs.Node, pbs.PutNodesByNodeDisksWipediskRequest{Disk: "sdz"}); err != nil || got.Answer == nil {
		t.Errorf("wiping a disk there is not started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "No such device") {
		t.Errorf("wiping a disk there is not ended %q", end)
	}
}
