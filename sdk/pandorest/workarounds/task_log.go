package workarounds

import (
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// taskLog gives a task's log the answer it has: its lines, each with its number.
var taskLog = pandorest.WrongAnswers(pandorest.About{
	Name:    Service + "-task-log",
	Service: Service,
	Bug:     "GET /nodes/{node}/tasks/{upid}/log is declared to answer nothing, and answers the log's lines, each {n, t}: its number from 1 and its text. How many lines there are is sent as total, beside data and not in it.",
}, map[string]pandorest.Correction{
	"GET /api2/json/nodes/{node}/tasks/{upid}/log": {
		Declared: pandorest.JSON(),
		Answers: pandorest.Shape(&openapi.Schema{Type: openapi.TypeArray, Items: &openapi.Schema{
			Type:        openapi.TypeObject,
			Description: "A line of a task's log.",
			Required:    []string{"n", "t"},
			Properties: map[string]*openapi.Schema{
				"n": {Type: openapi.TypeInteger, Description: "The line's number, from 1."},
				"t": {Type: openapi.TypeString, Description: "The line's text."},
			},
		}}),
	},
})
