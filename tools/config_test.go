package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/pbs-mcp/sdk/pbstest"
)

// withVerifyJobs is the stand-in with one verify job, read by list and by name.
func withVerifyJobs(t *testing.T) *pbstest.Server {
	t.Helper()

	srv := pbstest.New(t)
	srv.Answer("GET /config/verify", `[{"id":"verify-all","store":"backups","schedule":"daily","comment":"every backup"}]`)
	srv.Answer("GET /config/verify/verify-all", `{"id":"verify-all","store":"backups","schedule":"daily","comment":"every backup","digest":"abc"}`)
	for _, call := range []string{"POST /config/verify", "PUT /config/verify/verify-all", "DELETE /config/verify/verify-all"} {
		srv.Answer(call, "null")
	}

	return srv
}

// sentBody is what a write sent, read as JSON.
func sentBody(t *testing.T, srv *pbstest.Server, call string) map[string]any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal([]byte(srv.Last(call).Body), &body); err != nil {
		t.Fatalf("%s sent %q: %v", call, srv.Last(call).Body, err)
	}

	return body
}

// A setting is made with the server's names for its settings, read back once made, and a dry run sends nothing.
func TestAThingIsMadeByItsSettingsAndReadBack(t *testing.T) {
	t.Parallel()

	srv := withVerifyJobs(t)
	s := session(t, srv, everything)
	args := map[string]any{"id": "verify-lab", "settings": map[string]any{"store": "backups", "ns": "lab", "max-depth": 0}}

	dry := s.Call(t, "verify_job_create", with(args, "dry_run", true))
	if changes := strings.Join(acctest.Strs(t, dry["changes"], "changes"), ""); changes != `would make the verify job verify-lab: max-depth 0, ns "lab", store "backups"` || dry["settings"] != nil {
		t.Errorf("a dry run = %v", dry)
	}
	if made := srv.Requests("POST /config/verify"); len(made) != 0 {
		t.Fatalf("a dry run sent %v", made)
	}

	srv.Answer("GET /config/verify/verify-lab", `{"id":"verify-lab","store":"backups","ns":"lab","max-depth":0,"digest":"def"}`)
	out := s.Call(t, "verify_job_create", args)
	body := sentBody(t, srv, "POST /config/verify")
	if body["id"] != "verify-lab" || body["store"] != "backups" || body["ns"] != "lab" {
		t.Errorf("sent %v", body)
	}
	settings := acctest.Object(t, out["settings"], "settings")
	if settings["ns"] != "lab" || settings["digest"] != nil {
		t.Errorf("read back as %v", settings)
	}

	if msg := s.CallErr(t, "verify_job_create", map[string]any{"id": "verify-all", "settings": map[string]any{"store": "backups"}}); !strings.Contains(msg, "there is a verify job \"verify-all\" already: verify_job_update changes it") {
		t.Errorf("making one that is there = %q", msg)
	}
	if msg := s.CallErr(t, "verify_job_create", map[string]any{"id": "verify-x", "settings": map[string]any{"store": "backups", "nope": 1}}); !strings.Contains(msg, "nope") {
		t.Errorf("a setting there is not = %q", msg)
	}
}

// An update sends only what it is given, says what changes from what to what, and puts back to its default what it is asked to unset.
func TestAnUpdateSaysWhatChanges(t *testing.T) {
	t.Parallel()

	srv := withVerifyJobs(t)
	s := session(t, srv, everything)
	args := map[string]any{"id": "verify-all", "settings": map[string]any{"schedule": "weekly", "store": "backups"}, "unset": []any{"comment"}}

	dry := s.Call(t, "verify_job_update", with(args, "dry_run", true))
	want := []string{`would change schedule from "daily" to "weekly"`, `would put comment back to its default from "every backup"`}
	if got := acctest.Strs(t, dry["changes"], "changes"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("a dry run = %v", got)
	}
	if made := srv.Requests("PUT /config/verify/verify-all"); len(made) != 0 {
		t.Fatalf("a dry run sent %v", made)
	}

	s.Call(t, "verify_job_update", args)
	body := sentBody(t, srv, "PUT /config/verify/verify-all")
	if body["schedule"] != "weekly" || acctest.Strs(t, body["delete"], "delete")[0] != "comment" {
		t.Errorf("sent %v", body)
	}

	same := s.Call(t, "verify_job_update", map[string]any{"id": "verify-all", "settings": map[string]any{"schedule": "daily"}})
	if len(acctest.Strs(t, same["changes"], "changes")) != 0 || !strings.Contains(acctest.Str(same["note"]), "has these settings already") {
		t.Errorf("changing nothing = %v", same)
	}
	if n := len(srv.Requests("PUT /config/verify/verify-all")); n != 1 {
		t.Errorf("changing nothing sent a change: %d sent", n)
	}

	for args, says := range map[string]map[string]any{
		"nothing to change":           {"id": "verify-all"},
		"both set and unset":          {"id": "verify-all", "settings": map[string]any{"comment": "x"}, "unset": []any{"comment"}},
		"there are verify-all":        {"id": "gone", "settings": map[string]any{"comment": "x"}},
		"store does not equal any of": {"id": "verify-all", "unset": []any{"store"}},
	} {
		if msg := s.CallErr(t, "verify_job_update", says); !strings.Contains(msg, args) {
			t.Errorf("%v = %q, want it to say %q", says, msg, args)
		}
	}
}

// A family is made by its type, each setting going to that type's call; what the server never shows back is never answered, nor said in a change.
func TestAFamilyIsMadeByTypeAndKeepsItsSecrets(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	for _, kind := range []string{"gotify", "sendmail", "smtp", "webhook"} {
		srv.Answer("GET /config/notifications/endpoints/"+kind, `[]`)
	}
	srv.Answer("GET /config/notifications/endpoints/sendmail", `[{"name":"mail-ops","mailto":["ops@example.net"]}]`)
	srv.Answer("GET /config/notifications/endpoints/gotify/gotify-ops", `{"name":"gotify-ops","server":"https://gotify.example.net","token":"made-up-gotify-token"}`)
	srv.Answer("POST /config/notifications/endpoints/gotify", "null")
	s := session(t, srv, everything)

	if msg := s.CallErr(t, "notification_target_create", map[string]any{"name": "x", "type": "pager", "settings": map[string]any{}}); !strings.Contains(msg, "pager") {
		t.Errorf("a type there is not = %q", msg)
	}

	args := map[string]any{"name": "gotify-ops", "type": "gotify", "settings": map[string]any{"server": "https://gotify.example.net", "token": "made-up-gotify-token"}} //nolint:gosec // G101: a made-up token for a made-up server
	out := s.Call(t, "notification_target_create", args)
	if body := sentBody(t, srv, "POST /config/notifications/endpoints/gotify"); body["token"] != "made-up-gotify-token" || body["name"] != "gotify-ops" {
		t.Errorf("sent %v", body)
	}
	if text, _ := json.Marshal(out); strings.Contains(string(text), "made-up-gotify-token") || !strings.Contains(string(text), "token set") {
		t.Errorf("the token was answered, or not said to be set: %s", text)
	}

	items := acctest.Rows(t, s.Call(t, "notification_target_list", nil)["items"], "items")
	if len(items) != 1 || items[0]["type"] != "sendmail" || items[0]["name"] != "mail-ops" {
		t.Errorf("listed %v", items)
	}

	if msg := s.CallErr(t, "notification_target_create", map[string]any{"name": "y", "type": "sendmail", "settings": map[string]any{"server": "x"}}); !strings.Contains(msg, `a notification target of type sendmail has no setting "server"`) {
		t.Errorf("a setting of another type = %q", msg)
	}
}

// A realm the server always has is changed and never removed.
func TestABuiltInRealmIsChangedNotRemoved(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	for _, kind := range []string{"ldap", "ad", "openid"} {
		srv.Answer("GET /config/access/"+kind, `[]`)
	}
	srv.Answer("GET /config/access/pam", `{"comment":"Linux PAM standard authentication","default":false,"type":"pam"}`)
	srv.Answer("GET /config/access/pbs", `{"comment":"Proxmox Backup authentication server","default":true,"type":"pbs"}`)
	srv.Answer("PUT /config/access/pam", "null")
	s := session(t, srv, everything)

	items := acctest.Rows(t, s.Call(t, "realm_list", nil)["items"], "items")
	if len(items) != 2 || items[0]["realm"] != "pam" || items[1]["type"] != "pbs" {
		t.Errorf("listed %v", items)
	}

	if msg := s.CallErr(t, "realm_delete", map[string]any{"realm": "pam", "confirm": true}); !strings.Contains(msg, "is built in") {
		t.Errorf("removing pam = %q", msg)
	}
	if msg := s.CallErr(t, "realm_create", map[string]any{"realm": "x", "type": "pam"}); !strings.Contains(msg, "type") {
		t.Errorf("making a pam realm = %q", msg)
	}

	s.Call(t, "realm_update", map[string]any{"realm": "pam", "settings": map[string]any{"comment": "the machine's accounts"}})
	if body := sentBody(t, srv, "PUT /config/access/pam"); body["comment"] != "the machine's accounts" {
		t.Errorf("sent %v", body)
	}
}

// A removal says what would go, and goes only when confirmed.
func TestARemovalNeedsConfirm(t *testing.T) {
	t.Parallel()

	srv := withVerifyJobs(t)
	s := session(t, srv, everything)

	out := s.Call(t, "verify_job_delete", map[string]any{"id": "verify-all"})
	if acctest.BoolOf(out["removed"]) || len(acctest.Strs(t, out["would_go"], "would_go")) != 1 || len(srv.Requests("DELETE /config/verify/verify-all")) != 0 {
		t.Errorf("without confirm = %v", out)
	}

	out = s.Call(t, "verify_job_delete", map[string]any{"id": "verify-all", "confirm": true})
	if !acctest.BoolOf(out["removed"]) || len(srv.Requests("DELETE /config/verify/verify-all")) != 1 {
		t.Errorf("with confirm = %v", out)
	}

	if msg := s.CallErr(t, "verify_job_get", map[string]any{"id": "verify-gone"}); !strings.Contains(msg, `there is no verify job "verify-gone": there are verify-all`) {
		t.Errorf("one there is not = %q", msg)
	}
}

// A create's and an update's schema are the server's description of the call: its settings, their words, allowed values and limits.
func TestTheSchemasAreTheServersDescription(t *testing.T) {
	t.Parallel()

	schemas := map[string]any{}
	for _, tool := range listed(t, session(t, pbstest.New(t), everything)) {
		schemas[tool.Name] = tool.InputSchema
	}

	settings := propertiesOf(t, propertiesOf(t, schemas["verify_job_create"])["settings"])
	depth, _ := json.Marshal(settings["max-depth"])
	if !strings.Contains(string(depth), `"maximum":7`) || !strings.Contains(string(depth), "levels of namespaces") || settings["id"] != nil {
		t.Errorf("max-depth = %s, and id = %v", depth, settings["id"])
	}
	unset, _ := json.Marshal(propertiesOf(t, schemas["verify_job_update"])["unset"])
	if !strings.Contains(string(unset), `"comment"`) || strings.Contains(string(unset), `"store"`) {
		t.Errorf("unset = %s", unset)
	}
	family := propertiesOf(t, propertiesOf(t, schemas["notification_target_create"])["settings"])
	server, _ := json.Marshal(family["server"])
	if !strings.Contains(string(server), "gotify") || family["mailto"] == nil {
		t.Errorf("a family's settings: server = %s, mailto = %v", server, family["mailto"])
	}
}

// A switch the server leaves out because it is on reads as on, so turning it on changes nothing and turning it off is said as a change.
func TestASwitchLeftOutIsAtItsDefault(t *testing.T) {
	t.Parallel()

	srv := pbstest.New(t)
	srv.Answer("GET /access/users", `[{"userid":"audit@pbs"}]`)
	srv.Answer("GET /access/users/audit@pbs", `{"userid":"audit@pbs"}`)
	srv.Answer("PUT /access/users/audit@pbs", "null")
	s := session(t, srv, everything)

	if got := acctest.Object(t, s.Call(t, "user_get", map[string]any{"user": "audit@pbs"})["settings"], "settings"); !acctest.IsBool(got["enable"], true) {
		t.Errorf("user_get = %v", got)
	}
	if same := s.Call(t, "user_update", map[string]any{"user": "audit@pbs", "settings": map[string]any{"enable": true}}); len(acctest.Strs(t, same["changes"], "changes")) != 0 {
		t.Errorf("enabling one that is on = %v", same)
	}
	off := s.Call(t, "user_update", map[string]any{"user": "audit@pbs", "settings": map[string]any{"enable": false}, "dry_run": true})
	if got := strings.Join(acctest.Strs(t, off["changes"], "changes"), ""); got != "would change enable from true to false" {
		t.Errorf("disabling it = %q", got)
	}
}
