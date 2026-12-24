package tools

import (
	"context"

	"github.com/katbyte/pbs-mcp/sdk/pbs"
)

// kinds are the things kept in the server's settings that the five tools of config.go act on alike. What needs more than its settings, a datastore
// made or removed or a token's secret, has tools of its own beside them.
func (r *registry) kinds() []kind {
	c := r.pbs

	return []kind{
		{
			tool: "verify_job", noun: "verify job", toolset: "jobs", field: "id", arg: "id", listedBy: "verify_job_list",
			about: "A verify job reads a datastore's backups back on a schedule, to check each can still be restored whole.",
			flavours: []flavour{
				flavourOf("", "POST /config/verify", "PUT /config/verify/{id}", c.GetConfigVerify, c.GetConfigVerifyById, c.PostConfigVerify, c.PutConfigVerifyById, removing(c.DeleteConfigVerifyById)),
			},
		},
		{
			tool: "prune_job", noun: "prune job", toolset: "jobs", field: "id", arg: "id", listedBy: "prune_job_list",
			about: "A prune job removes the backups a datastore's keep rules no longer keep, on a schedule; garbage collection then frees their space.",
			flavours: []flavour{
				flavourOf("", "POST /config/prune", "PUT /config/prune/{id}", c.GetConfigPrune, c.GetConfigPruneById, c.PostConfigPrune, c.PutConfigPruneById, removing(c.DeleteConfigPruneById)),
			},
		},
		{
			tool: "sync_job", noun: "sync job", toolset: "jobs", field: "id", arg: "id", listedBy: "sync_job_list",
			about: "A sync job copies backups on a schedule: pulled from a remote, or from another datastore on this server with no remote, or pushed to a remote.",
			flavours: []flavour{
				flavourOf("", "POST /config/sync", "PUT /config/sync/{id}", r.allSyncJobs, c.GetConfigSyncById, c.PostConfigSync, c.PutConfigSyncById, removing(c.DeleteConfigSyncById)),
			},
		},
		{
			tool: "remote", noun: "remote", toolset: "jobs", field: "name", arg: "name", listedBy: "remote_list", hidden: []string{"password"},
			about: "A remote is another backup server a sync job copies from or to, with the token it signs in with and its certificate's fingerprint.",
			flavours: []flavour{
				flavourOf("", "POST /config/remote", "PUT /config/remote/{name}", c.GetConfigRemote, c.GetConfigRemoteByName, c.PostConfigRemote, c.PutConfigRemoteByName, removing(c.DeleteConfigRemoteByName)),
			},
		},
		{
			tool: "traffic_control", noun: "traffic control rule", toolset: "jobs", field: "name", arg: "name",
			about: "A traffic control rule limits how fast backups and syncs move to and from the networks it names, at the times it names.",
			flavours: []flavour{
				flavourOf("", "POST /config/traffic-control", "PUT /config/traffic-control/{name}", c.GetConfigTrafficControl, c.GetConfigTrafficControlByName, c.PostConfigTrafficControl, c.PutConfigTrafficControlByName, removing(c.DeleteConfigTrafficControlByName)),
			},
		},
		{
			tool: "datastore", noun: "datastore", toolset: "datastores", field: "name", arg: "datastore", listedBy: "datastore_list", noCreate: true, noDelete: true,
			about: "A datastore is where backups are kept, with its schedules for garbage collection and pruning, its keep rules and its maintenance mode.",
			flavours: []flavour{
				flavourOf("", "POST /config/datastore", "PUT /config/datastore/{name}", c.GetConfigDatastore, c.GetConfigDatastoreByName, c.PostConfigDatastore, c.PutConfigDatastoreByName, removing(c.DeleteConfigDatastoreByName)),
			},
		},
		{
			tool: "s3_endpoint", noun: "S3 endpoint", toolset: "datastores", field: "id", arg: "id", hidden: []string{"secret-key"},
			about: "An S3 endpoint is an object store a datastore can keep its data in, and the keys it signs in with.",
			flavours: []flavour{
				flavourOf("", "POST /config/s3", "PUT /config/s3/{id}", c.GetConfigS3, c.GetConfigS3ById, c.PostConfigS3, c.PutConfigS3ById, removing(c.DeleteConfigS3ById)),
			},
		},
		{
			tool: "notification_target", noun: "notification target", toolset: "notifications", field: "name", arg: "name", hidden: []string{"password", "secret", "token"},
			about: "A notification target is where the server sends word of a finished job or a problem: a Gotify server, mail by sendmail or SMTP, or a webhook.",
			flavours: []flavour{
				flavourOf("gotify", "POST /config/notifications/endpoints/gotify", "PUT /config/notifications/endpoints/gotify/{name}", c.GetConfigNotificationsEndpointsGotify, c.GetConfigNotificationsEndpointsGotifyByName, c.PostConfigNotificationsEndpointsGotify, c.PutConfigNotificationsEndpointsGotifyByName, removingPlain(c.DeleteConfigNotificationsEndpointsGotifyByName)),
				flavourOf("sendmail", "POST /config/notifications/endpoints/sendmail", "PUT /config/notifications/endpoints/sendmail/{name}", c.GetConfigNotificationsEndpointsSendmail, c.GetConfigNotificationsEndpointsSendmailByName, c.PostConfigNotificationsEndpointsSendmail, c.PutConfigNotificationsEndpointsSendmailByName, removingPlain(c.DeleteConfigNotificationsEndpointsSendmailByName)),
				flavourOf("smtp", "POST /config/notifications/endpoints/smtp", "PUT /config/notifications/endpoints/smtp/{name}", c.GetConfigNotificationsEndpointsSmtp, c.GetConfigNotificationsEndpointsSmtpByName, c.PostConfigNotificationsEndpointsSmtp, c.PutConfigNotificationsEndpointsSmtpByName, removingPlain(c.DeleteConfigNotificationsEndpointsSmtpByName)),
				flavourOf("webhook", "POST /config/notifications/endpoints/webhook", "PUT /config/notifications/endpoints/webhook/{name}", c.GetConfigNotificationsEndpointsWebhook, c.GetConfigNotificationsEndpointsWebhookByName, c.PostConfigNotificationsEndpointsWebhook, c.PutConfigNotificationsEndpointsWebhookByName, removingPlain(c.DeleteConfigNotificationsEndpointsWebhookByName)),
			},
		},
		{
			tool: "notification_matcher", noun: "notification matcher", toolset: "notifications", field: "name", arg: "name",
			about: "A notification matcher picks which notifications go to which targets, by their kind, severity and fields, and at which times.",
			flavours: []flavour{
				flavourOf("", "POST /config/notifications/matchers", "PUT /config/notifications/matchers/{name}", c.GetConfigNotificationsMatchers, getting(c.GetConfigNotificationsMatchersByName), c.PostConfigNotificationsMatchers, c.PutConfigNotificationsMatchersByName, removingPlain(c.DeleteConfigNotificationsMatchersByName)),
			},
		},
		{
			tool: "metrics_server", noun: "metrics server", toolset: "system", field: "name", arg: "name", hidden: []string{"token"},
			about: "A metrics server is an InfluxDB the server sends its usage figures to, over HTTP or UDP.",
			flavours: []flavour{
				flavourOf("influxdb-http", "POST /config/metrics/influxdb-http", "PUT /config/metrics/influxdb-http/{name}", c.GetConfigMetricsInfluxdbHttp, c.GetConfigMetricsInfluxdbHttpByName, c.PostConfigMetricsInfluxdbHttp, c.PutConfigMetricsInfluxdbHttpByName, removing(c.DeleteConfigMetricsInfluxdbHttpByName)),
				flavourOf("influxdb-udp", "POST /config/metrics/influxdb-udp", "PUT /config/metrics/influxdb-udp/{name}", c.GetConfigMetricsInfluxdbUdp, c.GetConfigMetricsInfluxdbUdpByName, c.PostConfigMetricsInfluxdbUdp, c.PutConfigMetricsInfluxdbUdpByName, removing(c.DeleteConfigMetricsInfluxdbUdpByName)),
			},
		},
		{
			tool: "user", noun: "user", toolset: "access", field: "userid", arg: "user", hidden: []string{"password"},
			about: "A user signs in to the server; what it may do is what the acl grants it. A user of the pbs realm has a password the server keeps.",
			flavours: []flavour{
				flavourOf("", "POST /access/users", "PUT /access/users/{userid}", listing(c.GetAccessUsers), c.GetAccessUsersByUserid, c.PostAccessUsers, c.PutAccessUsersByUserid, removing(c.DeleteAccessUsersByUserid)),
			},
		},
		{
			tool: "realm", noun: "realm", toolset: "access", field: "realm", arg: "realm", hidden: []string{"password", "client-key"},
			about: "A realm is where users sign in from: the machine's own accounts (pam), the server's (pbs), or an LDAP, Active Directory or OpenID server.",
			flavours: []flavour{
				flavourOf("ldap", "POST /config/access/ldap", "PUT /config/access/ldap/{realm}", c.GetConfigAccessLdap, c.GetConfigAccessLdapByRealm, c.PostConfigAccessLdap, c.PutConfigAccessLdapByRealm, removing(c.DeleteConfigAccessLdapByRealm)),
				flavourOf("ad", "POST /config/access/ad", "PUT /config/access/ad/{realm}", c.GetConfigAccessAd, c.GetConfigAccessAdByRealm, c.PostConfigAccessAd, c.PutConfigAccessAdByRealm, removing(c.DeleteConfigAccessAdByRealm)),
				flavourOf("openid", "POST /config/access/openid", "PUT /config/access/openid/{realm}", c.GetConfigAccessOpenid, c.GetConfigAccessOpenidByRealm, c.PostConfigAccessOpenid, c.PutConfigAccessOpenidByRealm, removing(c.DeleteConfigAccessOpenidByRealm)),
				builtinOf("pam", "PUT /config/access/pam", "realm", c.GetConfigAccessPam, c.PutConfigAccessPam),
				builtinOf("pbs", "PUT /config/access/pbs", "realm", c.GetConfigAccessPbs, c.PutConfigAccessPbs),
			},
		},
		{
			tool: "acme_plugin", noun: "ACME plugin", toolset: "system", field: "id", named: "plugin", arg: "id", hidden: []string{"data"},
			about: "An ACME plugin proves to a certificate authority that the server's domain is its own, through a DNS provider's API, when the server orders a certificate.",
			flavours: []flavour{
				flavourOf("", "POST /config/acme/plugins", "PUT /config/acme/plugins/{id}", c.GetConfigAcmePlugins, c.GetConfigAcmePluginsById, c.PostConfigAcmePlugins, c.PutConfigAcmePluginsById, removingPlain(c.DeleteConfigAcmePluginsById)),
			},
		},
		{
			tool: "server_config", noun: "server", toolset: "system", field: "node", arg: "node", single: true,
			about: "They are its description and location, the address its mail comes from, the proxy it reaches the internet through, its TLS ciphers, its web interface's language, how many days it keeps task logs, the words shown before sign-in, and the domains its ACME certificate is for.",
			flavours: []flavour{
				builtinOf("localhost", "PUT /nodes/{node}/config", "node", func(ctx context.Context) (pbs.GetNodesByNodeConfigResponse, error) {
					return c.GetNodesByNodeConfig(ctx, node)
				}, func(ctx context.Context, b pbs.PutNodesByNodeConfigRequest) (pbs.PutNodesByNodeConfigResponse, error) {
					return c.PutNodesByNodeConfig(ctx, node, b)
				}),
			},
		},
		{
			tool: "dns", noun: "DNS", toolset: "system", field: "node", arg: "node", single: true,
			about: "They are the name servers the server asks, up to three, and the domain a short name is looked up in.",
			flavours: []flavour{
				builtinOf("localhost", "PUT /nodes/{node}/dns", "node", func(ctx context.Context) (pbs.GetNodesByNodeDnsResponse, error) {
					return c.GetNodesByNodeDns(ctx, node)
				}, func(ctx context.Context, b pbs.PutNodesByNodeDnsRequest) (pbs.PutNodesByNodeDnsResponse, error) {
					return c.PutNodesByNodeDns(ctx, node, b)
				}),
			},
		},
		{
			tool: "time", noun: "clock", toolset: "system", field: "node", arg: "node", single: true,
			about: "Its time zone is what can be changed; the time now, there and in UTC, is read beside it.",
			flavours: []flavour{
				builtinOf("localhost", "PUT /nodes/{node}/time", "node", func(ctx context.Context) (pbs.GetNodesByNodeTimeResponse, error) {
					return c.GetNodesByNodeTime(ctx, node)
				}, func(ctx context.Context, b pbs.PutNodesByNodeTimeRequest) (pbs.PutNodesByNodeTimeResponse, error) {
					return c.PutNodesByNodeTime(ctx, node, b)
				}),
			},
		},
		{
			tool: "tape_pool", noun: "media pool", toolset: "tape", field: "name", arg: "name",
			about: "A media pool is a set of tapes a tape backup writes to, with when a tape is full, when it may be written over, and the key it is encrypted with.",
			flavours: []flavour{
				flavourOf("", "POST /config/media-pool", "PUT /config/media-pool/{name}", c.GetConfigMediaPool, c.GetConfigMediaPoolByName, c.PostConfigMediaPool, c.PutConfigMediaPoolByName, removingPlain(c.DeleteConfigMediaPoolByName)),
			},
		},
		{
			tool: "tape_backup_job", noun: "tape backup job", toolset: "tape", field: "id", arg: "id",
			about: "A tape backup job writes a datastore's backups to a media pool's tapes on a schedule.",
			flavours: []flavour{
				flavourOf("", "POST /config/tape-backup-job", "PUT /config/tape-backup-job/{id}", c.GetConfigTapeBackupJob, c.GetConfigTapeBackupJobById, c.PostConfigTapeBackupJob, c.PutConfigTapeBackupJobById, removing(c.DeleteConfigTapeBackupJobById)),
			},
		},
	}
}

// allSyncJobs lists every sync job: the server lists only those that pull unless asked for all.
func (r *registry) allSyncJobs(ctx context.Context) (pbs.GetConfigSyncResponse, error) {
	return r.pbs.GetConfigSync(ctx, pbs.GetConfigSyncOptions{SyncDirection: "all"})
}
