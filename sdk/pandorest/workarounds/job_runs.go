package workarounds

import (
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// upid is the answer of a call that starts a task: the task's ID.
var upid = pandorest.Shape(&openapi.Schema{Type: openapi.TypeString, Description: "The ID of the task the call started, which the calls under /nodes/{node}/tasks/{upid} take."})

// jobRuns give the calls that run a job now the answer they have: the task each starts.
var jobRuns = pandorest.UndeclaredAnswers(pandorest.About{
	Name:    Service + "-job-runs",
	Service: Service,
	Bug:     "POST /admin/prune/{id}/run, /admin/sync/{id}/run and /admin/verify/{id}/run are declared to answer nothing, and each answers the ID of the task it started, as POST /admin/datastore/{store}/gc is declared to.",
}, map[string]pandorest.Answer{
	"POST /api2/json/admin/prune/{id}/run":  upid,
	"POST /api2/json/admin/sync/{id}/run":   upid,
	"POST /api2/json/admin/verify/{id}/run": upid,
})
