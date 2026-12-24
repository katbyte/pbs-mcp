package workarounds

import (
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// taskStarts give the other calls that start a task the answer they have: the task each starts.
var taskStarts = pandorest.UndeclaredAnswers(pandorest.About{
	Name:    Service + "-task-starts",
	Service: Service,
	Bug:     "Making a datastore, a one-off pull or push, running a tape backup job, ordering or renewing a certificate, signing up, changing or leaving an ACME account, and starting, stopping, restarting or reloading a service are each declared to answer nothing, and each answers the ID of the task it started.",
}, map[string]pandorest.Answer{
	"POST /api2/json/config/datastore":                           upid,
	"POST /api2/json/pull":                                       upid,
	"POST /api2/json/push":                                       upid,
	"POST /api2/json/tape/backup/{id}":                           upid,
	"POST /api2/json/nodes/{node}/certificates/acme/certificate": upid,
	"PUT /api2/json/nodes/{node}/certificates/acme/certificate":  upid,
	"POST /api2/json/config/acme/account":                        upid,
	"PUT /api2/json/config/acme/account/{name}":                  upid,
	"DELETE /api2/json/config/acme/account/{name}":               upid,
	"POST /api2/json/nodes/{node}/services/{service}/start":      upid,
	"POST /api2/json/nodes/{node}/services/{service}/stop":       upid,
	"POST /api2/json/nodes/{node}/services/{service}/restart":    upid,
	"POST /api2/json/nodes/{node}/services/{service}/reload":     upid,
})

// namespaceRemoved gives removing a namespace the answer it has: what it removed with it.
var namespaceRemoved = pandorest.UndeclaredAnswers(pandorest.About{
	Name:    Service + "-namespace-removed",
	Service: Service,
	Bug:     "DELETE /admin/datastore/{store}/namespace is declared to answer nothing, and answers how many backup groups and backups it removed, and how many protected backups it left.",
}, map[string]pandorest.Answer{
	"DELETE /api2/json/admin/datastore/{store}/namespace": pandorest.Shape(&openapi.Schema{
		Type:        openapi.TypeObject,
		Description: "What removing the namespace removed with it.",
		Properties: map[string]*openapi.Schema{
			"removed-groups":      {Type: openapi.TypeInteger, Description: "The backup groups removed."},
			"removed-snapshots":   {Type: openapi.TypeInteger, Description: "The backups removed."},
			"protected-snapshots": {Type: openapi.TypeInteger, Description: "The protected backups left in place, which keep the namespace."},
		},
	}),
})

// keyMade gives making an encryption key the answer it has: the key itself, as a key file.
var keyMade = pandorest.UndeclaredAnswers(pandorest.About{
	Name:    Service + "-key-made",
	Service: Service,
	Bug:     "POST /config/encryption-keys is declared to answer nothing, and answers the key it made or took, as a key file: when it was made, its fingerprint, and the key itself.",
}, map[string]pandorest.Answer{
	"POST /api2/json/config/encryption-keys": pandorest.JSON(),
})
