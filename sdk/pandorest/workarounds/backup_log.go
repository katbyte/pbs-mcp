package workarounds

import (
	"errors"
	"slices"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// backupLog sends a backup's log as the server takes it: which backup in the address, and the log itself as the body, a blob as the backup client
// writes one.
type backupLog struct{}

func (backupLog) Name() string    { return Service + "-backup-log" }
func (backupLog) Service() string { return Service }
func (backupLog) Bug() string {
	return "POST /admin/datastore/{store}/upload-backup-log declares which backup the log is for as a JSON body, and the server reads that from the address and the log from the body: no log can be sent."
}

func (backupLog) Apply(spec *openapi.Spec) error {
	op, err := pandorest.Operation(spec, "POST", "/api2/json/admin/datastore/{store}/upload-backup-log")
	if err != nil {
		return err
	}
	if op.RequestBody == nil {
		return errors.New("upload-backup-log declares no body now")
	}
	ct, ok := openapi.PickJSON(op.RequestBody.Content)
	if !ok || op.RequestBody.Content[ct].Schema == nil {
		return errors.New("upload-backup-log no longer declares a JSON body")
	}

	body := op.RequestBody.Content[ct].Schema
	for _, name := range openapi.SortedKeys(body.Properties) {
		op.Parameters = append(op.Parameters, &openapi.Parameter{Name: name, In: "query", Required: slices.Contains(body.Required, name), Schema: body.Properties[name]})
	}
	op.RequestBody = &openapi.RequestBody{Required: true, Content: map[string]*openapi.MediaType{"application/octet-stream": {Schema: &openapi.Schema{Type: openapi.TypeString, Format: "binary"}}}}

	return nil
}
