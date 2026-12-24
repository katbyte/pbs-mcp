package workarounds

import (
	"errors"

	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// aptDigest gives a repository file's digest the shape the server sends it in: the 32 bytes of its SHA-256, each as a number.
type aptDigest struct{}

func (aptDigest) Name() string    { return Service + "-apt-digest" }
func (aptDigest) Service() string { return Service }
func (aptDigest) Bug() string {
	return "GET /nodes/{node}/apt/repositories declares each file's digest as hex text, and the server sends a list of 32 numbers, the bytes of its SHA-256: no list of repositories can be read."
}

func (aptDigest) Apply(spec *openapi.Spec) error {
	op, err := pandorest.Operation(spec, "GET", "/api2/json/nodes/{node}/apt/repositories")
	if err != nil {
		return err
	}
	media, err := pandorest.JSONResponse(op, "answer")
	if err != nil {
		return err
	}

	files := media.Schema.Properties["files"]
	if files == nil || files.Items == nil {
		return errors.New("the repositories answer has no list of files now")
	}
	digest := files.Items.Properties["digest"]
	if digest == nil {
		return errors.New("a repository file has no digest now")
	}
	if digest.Type != openapi.TypeString {
		return errors.New("a repository file's digest is no longer declared as text")
	}

	files.Items.Properties["digest"] = &openapi.Schema{
		Type:        openapi.TypeArray,
		Description: "The SHA-256 of the file, its 32 bytes each as a number.",
		Items:       &openapi.Schema{Type: openapi.TypeInteger},
	}

	return nil
}
