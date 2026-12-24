//go:build acceptance

package pbs_test

// Every kind of setting the server keeps, made, read back, changed and removed by the client's own calls for it, so each request is one the server
// takes as the client builds it. A kind the test server cannot make, a directory realm, an ACME account, a real tape drive or changer, is asked for
// all the same, and the server's refusal says the request reached the check that stops it.

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"

	"github.com/katbyte/pbs-mcp/lib/testenv"
	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// record is one kind of setting by the client's calls for it. read gives the field change changes, before once made and after once changed.
type record struct {
	kind          string
	make          func(ctx context.Context) error
	read          func(ctx context.Context) (string, error)
	change        func(ctx context.Context) error
	remove        func(ctx context.Context) error
	before, after string
}

const (
	madeBy    = "made by the SDK"
	changedBy = "changed by the SDK"
)

// refused checks a call the server should refuse was refused, in these words.
func refused(t *testing.T, what string, err error, says string) {
	t.Helper()

	if err == nil || !strings.Contains(err.Error(), says) {
		t.Errorf("%s = %v, want a refusal saying %q", what, err, says)
	}
}

// Each kind is made, read, changed, read again and removed, in turn: a sync job or a matcher names what is there already, so they do not run side by
// side, nor beside the sweep, which would find them listed.
//
//nolint:paralleltest // the parallel tests start only once it is done
func TestEveryRecordIsMadeChangedAndRemoved(t *testing.T) {
	c := admin(t)
	tapeKey := ""

	for _, r := range []record{
		{
			kind: "remote",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigRemote(ctx, pbs.PostConfigRemoteRequest{Name: "sdk-remote", Host: "192.0.2.10", AuthId: "sync@pbs", Password: "made-up-remote-password", Comment: madeBy}) //nolint:gosec // G101: a made-up password for the test server

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigRemoteByName(ctx, "sdk-remote")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigRemoteByName(ctx, "sdk-remote", pbs.PutConfigRemoteByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigRemoteByName(ctx, "sdk-remote")

				return err
			},
		},
		{
			kind: "sync job",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigSync(ctx, pbs.PostConfigSyncRequest{Id: "sdk-sync", Store: testenv.Archive, RemoteStore: testenv.Backups, Schedule: "monthly", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigSyncById(ctx, "sdk-sync")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigSyncById(ctx, "sdk-sync", pbs.PutConfigSyncByIdRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigSyncById(ctx, "sdk-sync")

				return err
			},
		},
		{
			kind: "prune job",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigPrune(ctx, pbs.PostConfigPruneRequest{Id: "sdk-prune", Store: testenv.Archive, Schedule: "monthly", KeepLast: 9, Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigPruneById(ctx, "sdk-prune")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigPruneById(ctx, "sdk-prune", pbs.PutConfigPruneByIdRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigPruneById(ctx, "sdk-prune")

				return err
			},
		},
		{
			kind: "verify job",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigVerify(ctx, pbs.PostConfigVerifyRequest{Id: "sdk-verify", Store: testenv.Archive, Schedule: "monthly", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigVerifyById(ctx, "sdk-verify")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigVerifyById(ctx, "sdk-verify", pbs.PutConfigVerifyByIdRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigVerifyById(ctx, "sdk-verify")

				return err
			},
		},
		{
			kind: "traffic limit",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigTrafficControl(ctx, pbs.PostConfigTrafficControlRequest{Name: "sdk-limit", Network: []string{"192.0.2.128/25"}, RateIn: "5MiB", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigTrafficControlByName(ctx, "sdk-limit")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigTrafficControlByName(ctx, "sdk-limit", pbs.PutConfigTrafficControlByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigTrafficControlByName(ctx, "sdk-limit")

				return err
			},
		},
		{
			// the server writes a rate its own way
			kind: "S3 endpoint", before: "1 MiB", after: "2 MiB",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigS3(ctx, pbs.PostConfigS3Request{Id: "sdk-s3", Endpoint: "s3.example.net", AccessKey: "made-up-access-key", SecretKey: "made-up-secret-key", RateIn: "1MiB"})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigS3ById(ctx, "sdk-s3")
				if err != nil {
					return "", err
				}

				return got.Answer.RateIn, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigS3ById(ctx, "sdk-s3", pbs.PutConfigS3ByIdRequest{RateIn: "2MiB"})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigS3ById(ctx, "sdk-s3")

				return err
			},
		},
		{
			kind: "InfluxDB over HTTP",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigMetricsInfluxdbHttp(ctx, pbs.PostConfigMetricsInfluxdbHttpRequest{Name: "sdk-http", Url: "https://influx.example.net:8086", Enable: new(false), Organization: "lab", Bucket: "pbs", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigMetricsInfluxdbHttpByName(ctx, "sdk-http")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigMetricsInfluxdbHttpByName(ctx, "sdk-http", pbs.PutConfigMetricsInfluxdbHttpByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigMetricsInfluxdbHttpByName(ctx, "sdk-http")

				return err
			},
		},
		{
			kind: "InfluxDB over UDP",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigMetricsInfluxdbUdp(ctx, pbs.PostConfigMetricsInfluxdbUdpRequest{Name: "sdk-udp", Host: "127.0.0.1:8089", Enable: new(false), Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigMetricsInfluxdbUdpByName(ctx, "sdk-udp")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigMetricsInfluxdbUdpByName(ctx, "sdk-udp", pbs.PutConfigMetricsInfluxdbUdpByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigMetricsInfluxdbUdpByName(ctx, "sdk-udp")

				return err
			},
		},
		{
			kind: "Gotify target",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigNotificationsEndpointsGotify(ctx, pbs.PostConfigNotificationsEndpointsGotifyRequest{Name: "sdk-gotify", Server: "https://gotify.example.net", Token: "made-up-gotify-token", Comment: madeBy}) //nolint:gosec // G101: a made-up token for a made-up server

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigNotificationsEndpointsGotifyByName(ctx, "sdk-gotify")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigNotificationsEndpointsGotifyByName(ctx, "sdk-gotify", pbs.PutConfigNotificationsEndpointsGotifyByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigNotificationsEndpointsGotifyByName(ctx, "sdk-gotify")

				return err
			},
		},
		{
			kind: "sendmail target",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigNotificationsEndpointsSendmail(ctx, pbs.PostConfigNotificationsEndpointsSendmailRequest{Name: "sdk-mail", Mailto: []string{"ops@example.net"}, Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigNotificationsEndpointsSendmailByName(ctx, "sdk-mail")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigNotificationsEndpointsSendmailByName(ctx, "sdk-mail", pbs.PutConfigNotificationsEndpointsSendmailByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigNotificationsEndpointsSendmailByName(ctx, "sdk-mail")

				return err
			},
		},
		{
			kind: "SMTP target",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigNotificationsEndpointsSmtp(ctx, pbs.PostConfigNotificationsEndpointsSmtpRequest{Name: "sdk-smtp", Server: "mail.example.net", FromAddress: "pbs@example.net", Mailto: []string{"ops@example.net"}, Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigNotificationsEndpointsSmtpByName(ctx, "sdk-smtp")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigNotificationsEndpointsSmtpByName(ctx, "sdk-smtp", pbs.PutConfigNotificationsEndpointsSmtpByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigNotificationsEndpointsSmtpByName(ctx, "sdk-smtp")

				return err
			},
		},
		{
			kind: "webhook target",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigNotificationsEndpointsWebhook(ctx, pbs.PostConfigNotificationsEndpointsWebhookRequest{Name: "sdk-hook", Url: "https://hook.example.net/pbs", Method: "post", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigNotificationsEndpointsWebhookByName(ctx, "sdk-hook")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigNotificationsEndpointsWebhookByName(ctx, "sdk-hook", pbs.PutConfigNotificationsEndpointsWebhookByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigNotificationsEndpointsWebhookByName(ctx, "sdk-hook")

				return err
			},
		},
		{
			kind: "notification matcher",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigNotificationsMatchers(ctx, pbs.PostConfigNotificationsMatchersRequest{Name: "sdk-match", Target: []string{"gotify-ops"}, MatchSeverity: []string{"error"}, Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigNotificationsMatchersByName(ctx, "sdk-match")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigNotificationsMatchersByName(ctx, "sdk-match", pbs.PutConfigNotificationsMatchersByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigNotificationsMatchersByName(ctx, "sdk-match")

				return err
			},
		},
		{
			kind: "media pool",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigMediaPool(ctx, pbs.PostConfigMediaPoolRequest{Name: "sdk-pool", Retention: "keep", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigMediaPoolByName(ctx, "sdk-pool")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigMediaPoolByName(ctx, "sdk-pool", pbs.PutConfigMediaPoolByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigMediaPoolByName(ctx, "sdk-pool")

				return err
			},
		},
		{
			kind: "tape backup job",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigTapeBackupJob(ctx, pbs.PostConfigTapeBackupJobRequest{Id: "sdk-tape-job", Store: testenv.Backups, Pool: testenv.TapePool, Drive: testenv.TapeDrive, Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigTapeBackupJobById(ctx, "sdk-tape-job")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigTapeBackupJobById(ctx, "sdk-tape-job", pbs.PutConfigTapeBackupJobByIdRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigTapeBackupJobById(ctx, "sdk-tape-job")

				return err
			},
		},
		{
			kind: "OpenID realm",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigAccessOpenid(ctx, pbs.PostConfigAccessOpenidRequest{Realm: "sdk-openid", IssuerUrl: "https://id.example.net", ClientId: "pbs", Comment: madeBy})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigAccessOpenidByRealm(ctx, "sdk-openid")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigAccessOpenidByRealm(ctx, "sdk-openid", pbs.PutConfigAccessOpenidByRealmRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigAccessOpenidByRealm(ctx, "sdk-openid")

				return err
			},
		},
		{
			kind: "ACME DNS plugin", before: "false", after: "true",
			make: func(ctx context.Context) error {
				_, err := c.PostConfigAcmePlugins(ctx, pbs.PostConfigAcmePluginsRequest{Id: "sdk-dns", Type: "dns", Api: "cf", Data: base64.StdEncoding.EncodeToString([]byte("CF_Token=made-up"))})

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigAcmePluginsById(ctx, "sdk-dns")
				if err != nil {
					return "", err
				}

				return strconv.FormatBool(got.Answer.Disable), nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigAcmePluginsById(ctx, "sdk-dns", pbs.PutConfigAcmePluginsByIdRequest{Disable: new(true)})

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigAcmePluginsById(ctx, "sdk-dns")

				return err
			},
		},
		{
			kind: "tape key",
			make: func(ctx context.Context) error {
				got, err := c.PostConfigTapeEncryptionKeys(ctx, pbs.PostConfigTapeEncryptionKeysRequest{Password: "made-up-tape-password", Hint: madeBy}) //nolint:gosec // G101: a made-up password for the test server
				if got.Answer != nil {
					tapeKey = *got.Answer
				}

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigTapeEncryptionKeysByFingerprint(ctx, tapeKey)
				if err != nil {
					return "", err
				}

				return got.Answer.Hint, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigTapeEncryptionKeysByFingerprint(ctx, tapeKey, pbs.PutConfigTapeEncryptionKeysByFingerprintRequest{Password: "made-up-tape-password", NewPassword: "made-up-tape-password-2", Hint: changedBy}) //nolint:gosec // G101: a made-up password for the test server

				return err
			},
			remove: func(ctx context.Context) error {
				_, err := c.DeleteConfigTapeEncryptionKeysByFingerprint(ctx, tapeKey)

				return err
			},
		},
		{
			kind: "datastore",
			make: func(ctx context.Context) error {
				got, err := c.PostConfigDatastore(ctx, pbs.PostConfigDatastoreRequest{Name: "sdk-store", Path: "/datastore/sdk-store", Comment: madeBy})
				if err == nil && got.Answer != nil {
					endOf(ctx, t, c, *got.Answer)
				}

				return err
			},
			read: func(ctx context.Context) (string, error) {
				got, err := c.GetConfigDatastoreByName(ctx, "sdk-store")
				if err != nil {
					return "", err
				}

				return got.Answer.Comment, nil
			},
			change: func(ctx context.Context) error {
				_, err := c.PutConfigDatastoreByName(ctx, "sdk-store", pbs.PutConfigDatastoreByNameRequest{Comment: changedBy})

				return err
			},
			remove: func(ctx context.Context) error {
				// a datastore that is not on a removable disk is not mounted or unmounted, nor one not on S3 refreshed from it
				refused(t, "mounting a datastore on no removable disk", errOf(c.PostAdminDatastoreByStoreMount(ctx, "sdk-store")), "removable")
				refused(t, "unmounting a datastore on no removable disk", errOf(c.PostAdminDatastoreByStoreUnmount(ctx, "sdk-store")), "removable")
				// the refresh fails as a task, and leaves the datastore in maintenance all the same
				if got, err := c.PutAdminDatastoreByStoreS3Refresh(ctx, "sdk-store"); err != nil || got.Answer == nil || !strings.Contains(endOf(ctx, t, c, *got.Answer), "not backed by S3") {
					t.Errorf("refreshing a datastore not on S3 = %v", err)
				}
				if got, err := c.GetConfigDatastoreByName(ctx, "sdk-store"); err != nil || got.Answer.MaintenanceMode != "s3-refresh" {
					t.Errorf("the datastore after a failed refresh: %v", err)
				}

				got, err := c.DeleteConfigDatastoreByName(ctx, "sdk-store", pbs.DeleteConfigDatastoreByNameOptions{DestroyData: new(true)})
				if err == nil && got.Answer != nil {
					endOf(ctx, t, c, *got.Answer)
				}

				return err
			},
		},
	} {
		ctx := t.Context()
		if r.before == "" {
			r.before, r.after = madeBy, changedBy
		}
		if err := r.make(ctx); err != nil {
			t.Errorf("making a %s: %v", r.kind, err)

			continue
		}
		if got, err := r.read(ctx); err != nil || got != r.before {
			t.Errorf("reading the %s made = %q, %v; want %q", r.kind, got, err, r.before)
		}
		if err := r.change(ctx); err != nil {
			t.Errorf("changing the %s: %v", r.kind, err)
		} else if got, err := r.read(ctx); err != nil || got != r.after {
			t.Errorf("reading the %s changed = %q, %v; want %q", r.kind, got, err, r.after)
		}
		if err := r.remove(ctx); err != nil {
			t.Errorf("removing the %s: %v", r.kind, err)
		} else if _, err := r.read(ctx); err == nil {
			t.Errorf("the %s is there once removed", r.kind)
		}
	}
}

// What the test server cannot make is asked for all the same: a directory realm checks its directory answers, an ACME account registers with an
// authority, and a tape drive or changer must be a real device. Each is refused, and so is reading, changing or removing one that is not there.
func TestRecordsTheTestServerCannotMake(t *testing.T) {
	t.Parallel()

	c := admin(t)
	ctx := t.Context()

	// nothing listens on port 1 of the server itself, so nothing outside it is asked
	refused(t, "making an AD realm with no directory", errOf(c.PostConfigAccessAd(ctx, pbs.PostConfigAccessAdRequest{Realm: "sdk-ad", Server1: "127.0.0.1", Port: 1})), "Connection refused")
	refused(t, "making an LDAP realm with no directory", errOf(c.PostConfigAccessLdap(ctx, pbs.PostConfigAccessLdapRequest{Realm: "sdk-ldap", Server1: "127.0.0.1", Port: 1, BaseDn: "dc=example,dc=net", UserAttr: "uid"})), "Connection refused")
	// an ACME account is registered, changed and removed by a task, which fails
	for what, call := range map[string]func() (pbs.PostConfigAcmeAccountResponse, error){
		"registering an ACME account with no authority": func() (pbs.PostConfigAcmeAccountResponse, error) {
			return c.PostConfigAcmeAccount(ctx, pbs.PostConfigAcmeAccountRequest{Name: "sdk-acme", Contact: "mailto:ops@example.net", Directory: "https://127.0.0.1:1/directory"})
		},
		"changing an ACME account that is not there": func() (pbs.PostConfigAcmeAccountResponse, error) {
			got, err := c.PutConfigAcmeAccountByName(ctx, "sdk-acme", pbs.PutConfigAcmeAccountByNameRequest{Contact: "mailto:ops@example.net"})

			return pbs.PostConfigAcmeAccountResponse{Answer: got.Answer}, err
		},
		"removing an ACME account that is not there": func() (pbs.PostConfigAcmeAccountResponse, error) {
			got, err := c.DeleteConfigAcmeAccountByName(ctx, "sdk-acme")

			return pbs.PostConfigAcmeAccountResponse{Answer: got.Answer}, err
		},
	} {
		got, err := call()
		if err != nil || got.Answer == nil {
			t.Errorf("%s started no task: %v", what, err)
		} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "TASK ERROR") {
			t.Errorf("%s ended %q", what, end)
		}
	}
	refused(t, "making a changer of no device", errOf(c.PostConfigChanger(ctx, pbs.PostConfigChangerRequest{Name: "sdk-changer", Path: "/dev/null"})), "/dev/null")
	refused(t, "making a drive of no device", errOf(c.PostConfigDrive(ctx, pbs.PostConfigDriveRequest{Name: "sdk-drive", Path: "/dev/null"})), "/dev/null")

	for what, call := range map[string]func() error{
		"reading an AD realm": func() error { return errOf(c.GetConfigAccessAdByRealm(ctx, "sdk-ad")) },
		"changing an AD realm": func() error {
			return errOf(c.PutConfigAccessAdByRealm(ctx, "sdk-ad", pbs.PutConfigAccessAdByRealmRequest{Comment: changedBy}))
		},
		"removing an AD realm":  func() error { return errOf(c.DeleteConfigAccessAdByRealm(ctx, "sdk-ad")) },
		"reading an LDAP realm": func() error { return errOf(c.GetConfigAccessLdapByRealm(ctx, "sdk-ldap")) },
		"changing an LDAP realm": func() error {
			return errOf(c.PutConfigAccessLdapByRealm(ctx, "sdk-ldap", pbs.PutConfigAccessLdapByRealmRequest{Comment: changedBy}))
		},
		"removing an LDAP realm":  func() error { return errOf(c.DeleteConfigAccessLdapByRealm(ctx, "sdk-ldap")) },
		"reading an ACME account": func() error { return errOf(c.GetConfigAcmeAccountByName(ctx, "sdk-acme")) },
		"reading a changer":       func() error { return errOf(c.GetConfigChangerByName(ctx, "sdk-changer")) },
		"changing a changer": func() error {
			return errOf(c.PutConfigChangerByName(ctx, "sdk-changer", pbs.PutConfigChangerByNameRequest{ExportSlots: "1"}))
		},
		"removing a changer":         func() error { return errOf(c.DeleteConfigChangerByName(ctx, "sdk-changer")) },
		"asking a changer its slots": func() error { return errOf(c.GetTapeChangerByNameStatus(ctx, "sdk-changer")) },
		"moving a tape in a changer": func() error {
			return errOf(c.PostTapeChangerByNameTransfer(ctx, "sdk-changer", pbs.PostTapeChangerByNameTransferRequest{From: 1, To: 2}))
		},
		"reading a drive": func() error { return errOf(c.GetConfigDriveByName(ctx, "sdk-drive")) },
		"changing a drive": func() error {
			return errOf(c.PutConfigDriveByName(ctx, "sdk-drive", pbs.PutConfigDriveByNameRequest{Path: "/dev/null"}))
		},
		"removing a drive": func() error { return errOf(c.DeleteConfigDriveByName(ctx, "sdk-drive")) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s that is not there worked", what)
		}
	}

	// a realm with no directory is not synced from one, and an OpenID realm whose provider is not there signs nobody in
	if got, err := c.PostAccessDomainsByRealmSync(ctx, "openid-lab", pbs.PostAccessDomainsByRealmSyncRequest{DryRun: new(true)}); err != nil || got.Answer == nil {
		t.Errorf("syncing an OpenID realm started no task: %v", err)
	} else if end := endOf(ctx, t, c, *got.Answer); !strings.Contains(end, "TASK ERROR") {
		t.Errorf("syncing an OpenID realm ended %q", end)
	}
	refused(t, "signing in through a provider that is not there", errOf(c.PostAccessOpenidAuthUrl(ctx, pbs.PostAccessOpenidAuthUrlRequest{Realm: "openid-lab", RedirectUrl: "https://pbs.example.net:8007"})), "Request failed")
	refused(t, "a sign-in the provider never began", errOf(c.PostAccessOpenidLogin(ctx, pbs.PostAccessOpenidLoginRequest{Code: "made-up-code", State: "made-up-state", RedirectUrl: "https://pbs.example.net:8007"})), "the sign-in was refused")

	// an S3 endpoint that is not there is not checked. The check makes its client first, and with it the counters a reset clears; a server emulated on
	// an Arm machine cannot make the client, so has no counters to reset
	checked := errOf(c.PutAdminS3ByS3EndpointIdCheck(ctx, "s3-lab", pbs.PutAdminS3ByS3EndpointIdCheckRequest{Bucket: "sdk-bucket"}))
	reset := errOf(c.PutAdminS3ByS3EndpointIdResetCounters(ctx, "s3-lab", pbs.PutAdminS3ByS3EndpointIdResetCountersRequest{Bucket: "sdk-bucket"}))
	switch {
	case checked != nil && strings.Contains(checked.Error(), "client creation failed"):
		refused(t, "resetting the counters of an S3 endpoint whose client was never made", reset, "Cannot find s3 counters file")
	case checked == nil || !strings.Contains(checked.Error(), "head object failed"):
		t.Errorf("checking an S3 endpoint that is not there = %v, want a refusal saying %q", checked, "head object failed")
	case reset != nil:
		t.Errorf("resetting the counters of an S3 endpoint once checked = %v", reset)
	}

	// a notification target that is not there gets no test
	refused(t, "testing a Gotify server that is not there", errOf(c.PostConfigNotificationsTargetsByNameTest(ctx, "gotify-ops")), "could not test target")

	// a changer's calls are listed under its name, there or not
	if _, err := c.GetTapeChangerByName(ctx, "sdk-changer"); err != nil {
		t.Errorf("the calls of a changer: %v", err)
	}
}

// The two sign-in realms every server has are changed and put back, as are the second-factor settings.
//
//nolint:paralleltest // the sweep reads them
func TestTheBuiltInRealmsAreChangedAndPutBack(t *testing.T) {
	c := admin(t)
	ctx := t.Context()

	pam, err := c.GetConfigAccessPam(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutConfigAccessPam(ctx, pbs.PutConfigAccessPamRequest{Comment: changedBy}); err != nil {
		t.Error(err)
	} else if got, err := c.GetConfigAccessPam(ctx); err != nil || got.Answer.Comment != changedBy {
		t.Errorf("the PAM realm changed = %+v, %v", got.Answer, err)
	}
	if _, err := c.PutConfigAccessPam(ctx, pbs.PutConfigAccessPamRequest{Comment: pam.Answer.Comment}); err != nil {
		t.Errorf("putting the PAM realm back: %v", err)
	}

	pbsRealm, err := c.GetConfigAccessPbs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutConfigAccessPbs(ctx, pbs.PutConfigAccessPbsRequest{Comment: changedBy}); err != nil {
		t.Error(err)
	} else if got, err := c.GetConfigAccessPbs(ctx); err != nil || got.Answer.Comment != changedBy {
		t.Errorf("the PBS realm changed = %+v, %v", got.Answer, err)
	}
	if _, err := c.PutConfigAccessPbs(ctx, pbs.PutConfigAccessPbsRequest{Comment: pbsRealm.Answer.Comment}); err != nil {
		t.Errorf("putting the PBS realm back: %v", err)
	}

	// the second-factor settings are root's to change
	webauthn, err := c.GetConfigAccessTfaWebauthn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	refused(t, "changing the second-factor settings as a token", errOf(c.PutConfigAccessTfaWebauthn(ctx, pbs.PutConfigAccessTfaWebauthnRequest{Rp: webauthn.Answer.Rp, Origin: webauthn.Answer.Origin, Id: "pbs.example.net"})), "permission check failed")
}
