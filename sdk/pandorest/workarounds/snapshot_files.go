package workarounds

import (
	"encoding/json"
	"errors"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// snapshotFiles gives a snapshot's files the shape the server sends them in: a record per archive, as the list of a snapshot's files describes one.
type snapshotFiles struct{}

func (snapshotFiles) Name() string    { return Service + "-snapshot-files" }
func (snapshotFiles) Service() string { return Service }
func (snapshotFiles) Bug() string {
	return "GET /admin/datastore/{store}/snapshots declares a snapshot's files as a list of names, and the server sends a record for each, its filename, crypt-mode and size, as GET /admin/datastore/{store}/files describes one: no list of snapshots can be read."
}

func (snapshotFiles) Apply(spec *openapi.Spec) error {
	entry, err := itemsOf(spec, "/api2/json/admin/datastore/{store}/files")
	if err != nil {
		return err
	}
	if entry.Properties["filename"] == nil {
		return errors.New("GET /admin/datastore/{store}/files no longer describes an archive by its filename")
	}

	snapshot, err := itemsOf(spec, "/api2/json/admin/datastore/{store}/snapshots")
	if err != nil {
		return err
	}
	files := propertyOf(snapshot, "files")
	if files == nil {
		return errors.New("a snapshot has no files now")
	}
	if files.Type != openapi.TypeArray || files.Items == nil || files.Items.Type != openapi.TypeString {
		return errors.New("a snapshot's files are no longer declared a list of names")
	}

	// a copy, so the two answers are typed apart and a change to one is not a change to the other
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	var record openapi.Schema
	if err := json.Unmarshal(data, &record); err != nil {
		return err
	}
	files.Items = &record

	return nil
}

// itemsOf is what each item of the list a GET answers is.
func itemsOf(spec *openapi.Spec, path string) (*openapi.Schema, error) {
	op, err := pandorest.Operation(spec, "GET", path)
	if err != nil {
		return nil, err
	}
	media, err := pandorest.JSONResponse(op, "answer")
	if err != nil {
		return nil, err
	}
	if media.Schema == nil || media.Schema.Type != openapi.TypeArray || media.Schema.Items == nil {
		return nil, errors.New("GET " + path + " no longer answers a list")
	}

	return media.Schema.Items, nil
}

// propertyOf is a record's field of a name, wherever the record keeps it: in its own fields, or in one of the records it is made of.
func propertyOf(schema *openapi.Schema, name string) *openapi.Schema {
	if p := schema.Properties[name]; p != nil {
		return p
	}
	for _, part := range schema.AllOf {
		if p := propertyOf(part, name); p != nil {
			return p
		}
	}

	return nil
}
