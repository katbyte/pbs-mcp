//go:build acceptance

package tools_test

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/lib/testenv"
)

// curatedLists are the kinds listed by a tool of their own, with more than their settings, and the field each answers its rows under.
var curatedLists = map[string]string{"verify_job": "verify_jobs", "prune_job": "prune_jobs", "sync_job": "sync_jobs", "remote": "remotes"}

// later is a schedule that never comes while the tests run.
const later = "2099-01-01 03:00"

// Every kind of setting is made, read back, listed, changed, put back to its default and removed through its tools, each as the server reads it.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestEveryKindIsMadeChangedAndRemoved(t *testing.T) {
	live(t)

	secret := suite.Secret("made-up-secret-" + strings.Repeat("7", 24))
	cases := []struct {
		tool, arg, name, typ string
		settings, change     map[string]any
	}{
		{"verify_job", "id", "tools-verify", "", map[string]any{"store": testenv.Backups, "ns": testenv.Lab, "max-depth": 0, "schedule": later, "comment": "made by the tools"}, map[string]any{"schedule": "2099-02-01 03:00"}},
		{"prune_job", "id", "tools-prune", "", map[string]any{"store": testenv.Archive, "schedule": later, "keep-last": 5, "comment": "made by the tools"}, map[string]any{"keep-last": 4}},
		{"sync_job", "id", "tools-sync", "", map[string]any{"store": testenv.Archive, "remote-store": testenv.Backups, "schedule": later, "comment": "made by the tools"}, map[string]any{"remove-vanished": true}},
		{"remote", "name", "tools-remote", "", map[string]any{"host": "pbs.example.net", "auth-id": "sync@pbs!copy", "password": secret, "comment": "made by the tools"}, map[string]any{"port": 8008}},
		{"traffic_control", "name", "tools-limit", "", map[string]any{"network": []any{"198.51.100.0/24"}, "rate-in": "10 MiB", "comment": "made by the tools"}, map[string]any{"rate-in": "20 MiB"}},
		{"s3_endpoint", "id", "tools-s3", "", map[string]any{"endpoint": "s3.example.net", "access-key": "made-up-key", "secret-key": secret}, map[string]any{"region": "lab"}},
		{"notification_target", "name", "tools-gotify", "gotify", map[string]any{"server": "https://gotify.example.net", "token": secret, "comment": "made by the tools"}, map[string]any{"server": "https://push.example.net"}},
		{"notification_target", "name", "tools-sendmail", "sendmail", map[string]any{"mailto": []any{"ops@example.net"}, "comment": "made by the tools"}, map[string]any{"from-address": "pbs@example.net"}},
		{"notification_target", "name", "tools-smtp", "smtp", map[string]any{"server": "mail.example.net", "from-address": "pbs@example.net", "mailto": []any{"ops@example.net"}, "password": secret, "comment": "made by the tools"}, map[string]any{"port": 2525}},
		{"notification_target", "name", "tools-webhook", "webhook", map[string]any{"url": "https://hook.example.net/pbs", "method": "post", "comment": "made by the tools"}, map[string]any{"method": "put"}},
		{"notification_matcher", "name", "tools-matcher", "", map[string]any{"target": []any{"gotify-ops"}, "match-severity": []any{"error"}, "comment": "made by the tools"}, map[string]any{"invert-match": true}},
		{"metrics_server", "name", "tools-influx", "influxdb-http", map[string]any{"url": "https://influx.example.net:8086", "organization": "lab", "bucket": "pbs", "token": secret, "enable": false, "comment": "made by the tools"}, map[string]any{"bucket": "backups"}},
		{"metrics_server", "name", "tools-udp", "influxdb-udp", map[string]any{"host": "192.0.2.20:8089", "enable": false, "comment": "made by the tools"}, map[string]any{"mtu": 1400}},
		{"user", "user", "tools-user@pbs", "", map[string]any{"email": "ops@example.net", "password": secret, "comment": "made by the tools"}, map[string]any{"firstname": "Lab"}},
		{"realm", "realm", "tools-openid", "openid", map[string]any{"issuer-url": "https://id.example.net", "client-id": "pbs", "client-key": secret, "comment": "made by the tools"}, map[string]any{"scopes": "email profile"}},
		{"acme_plugin", "id", "tools-dns", "", map[string]any{"type": "dns", "api": "cf", "data": base64.StdEncoding.EncodeToString([]byte("CF_Token=" + secret))}, map[string]any{"validation-delay": 60}},
		{"tape_pool", "name", "tools-pool", "", map[string]any{"retention": "keep", "comment": "made by the tools"}, map[string]any{"allocation": "always"}},
		{"tape_backup_job", "id", "tools-tape", "", map[string]any{"store": testenv.Archive, "pool": testenv.TapePool, "drive": testenv.TapeDrive, "schedule": later, "comment": "made by the tools"}, map[string]any{"latest-only": true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			key := map[string]any{c.arg: c.name}
			suite.DeleteLaterIfThere(t, c.tool+"_delete", with(key, "confirm", true), "there is no")
			create := with(key, "settings", c.settings)
			if c.typ != "" {
				create = with(create, "type", c.typ)
			}

			dry := suite.Call(t, c.tool+"_create", with(create, "dry_run", true))
			if !acctest.BoolOf(dry["dry_run"]) || !strings.HasPrefix(strings.Join(acctest.Strs(t, dry["changes"], "changes"), ""), "would make") {
				t.Errorf("a dry run = %v", dry)
			}
			if msg := suite.CallErr(t, c.tool+"_get", key); !strings.Contains(msg, "there is no") {
				t.Fatalf("a dry run made it, or reading one there is not = %q", msg)
			}

			made := acctest.Object(t, suite.Call(t, c.tool+"_create", create)["settings"], "settings")
			got := acctest.Object(t, suite.Call(t, c.tool+"_get", key)["settings"], "settings")
			for _, name := range []string{"comment", "store", "server", "url", "host"} {
				if want, ok := c.settings[name]; ok && fmt.Sprint(got[name]) != fmt.Sprint(want) {
					t.Errorf("%s reads back as %v, want %v: %v", name, got[name], want, made)
				}
			}
			if c.typ != "" && got["type"] != c.typ {
				t.Errorf("its type reads as %v", got["type"])
			}

			list, field, rowKey := c.tool+"_list", "items", map[string]string{"id": "id", "name": "name", "user": "userid", "realm": "realm"}[c.arg]
			if c.tool == "acme_plugin" {
				rowKey = "plugin"
			}
			if curated, ok := curatedLists[c.tool]; ok {
				list, field = c.tool+"_list", curated
			}
			if _, ok := rows(t, suite, list, nil, field, rowKey)[c.name]; !ok {
				t.Errorf("%s does not list it", list)
			}

			changed := suite.Call(t, c.tool+"_update", with(key, "settings", c.change))
			after := acctest.Object(t, changed["settings"], "settings")
			for name, want := range c.change {
				if fmt.Sprint(after[name]) != fmt.Sprint(want) {
					t.Errorf("%s changed to %v, want %v", name, after[name], want)
				}
			}
			if _, ok := c.settings["comment"]; ok {
				unset := acctest.Object(t, suite.Call(t, c.tool+"_update", with(key, "unset", []any{"comment"}))["settings"], "settings")
				if unset["comment"] != nil {
					t.Errorf("unset comment left %v", unset["comment"])
				}
			}

			kept := suite.Call(t, c.tool+"_delete", key)
			if acctest.BoolOf(kept["removed"]) {
				t.Errorf("removed without confirm: %v", kept)
			}
			if gone := suite.Call(t, c.tool+"_delete", with(key, "confirm", true)); !acctest.BoolOf(gone["removed"]) {
				t.Errorf("with confirm = %v", gone)
			}
			if msg := suite.CallErr(t, c.tool+"_get", key); !strings.Contains(msg, "there is no") {
				t.Errorf("once removed, reading it = %q", msg)
			}
		})
	}
}

// Each setting the server has once is read, changed, and put back as it was.
//
//nolint:paralleltest // the tests share one server, and some change what others read
func TestEachSettingTheServerHasOnceIsChangedAndPutBack(t *testing.T) {
	live(t)

	cases := []struct {
		tool, name string
		value      any
		// refused is what the server says when it cannot make the change: Docker holds the container's resolv.conf in place
		refused string
	}{
		{tool: "server_config", name: "email-from", value: "pbs@example.net"},
		{tool: "server_config", name: "task-log-max-days", value: 30},
		{tool: "dns", name: "search", value: "lab.example.net", refused: "Device or resource busy"},
		{tool: "time", name: "timezone", value: "Europe/Vienna"},
	}
	for _, c := range cases {
		t.Run(c.tool+"/"+c.name, func(t *testing.T) {
			was := acctest.Object(t, suite.Call(t, c.tool+"_get", nil)["settings"], "settings")
			dry := suite.Call(t, c.tool+"_update", map[string]any{"settings": map[string]any{c.name: c.value}, "dry_run": true})
			if len(acctest.Strs(t, dry["changes"], "changes")) != 1 {
				t.Errorf("a dry run = %v", dry)
			}
			if c.refused != "" {
				if msg := suite.CallErr(t, c.tool+"_update", map[string]any{"settings": map[string]any{c.name: c.value}}); !strings.Contains(msg, c.refused) {
					t.Errorf("a change the server cannot make = %q, want it to say %q", msg, c.refused)
				}

				return
			}
			if previous, ok := was[c.name]; ok {
				suite.PutBack(t, c.tool+"_update", map[string]any{"settings": map[string]any{c.name: previous}})
			} else {
				suite.PutBack(t, c.tool+"_update", map[string]any{"unset": []any{c.name}})
			}
			changed := acctest.Object(t, suite.Call(t, c.tool+"_update", map[string]any{"settings": map[string]any{c.name: c.value}})["settings"], "settings")
			if fmt.Sprint(changed[c.name]) != fmt.Sprint(c.value) {
				t.Errorf("%s reads back as %v", c.name, changed[c.name])
			}
			if got := acctest.Object(t, suite.Call(t, c.tool+"_get", nil)["settings"], "settings"); fmt.Sprint(got[c.name]) != fmt.Sprint(c.value) {
				t.Errorf("%s_get reads %v", c.tool, got[c.name])
			}
		})
	}
}
