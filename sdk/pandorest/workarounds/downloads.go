package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// downloads gives the reads that download a backup's files the answer they have: the file itself.
var downloads = pandorest.WrongAnswers(pandorest.About{
	Name:    Service + "-downloads",
	Service: Service,
	Bug:     "GET /admin/datastore/{store}/download, download-decoded and pxar-file-download are declared to answer nothing, and each answers a file as it is, not wrapped in data: one of a backup's files, the same decoded, or one file from inside an archive.",
}, map[string]pandorest.Correction{
	"GET /api2/json/admin/datastore/{store}/download":           {Declared: pandorest.JSON(), Answers: pandorest.File("application/octet-stream")},
	"GET /api2/json/admin/datastore/{store}/download-decoded":   {Declared: pandorest.JSON(), Answers: pandorest.File("application/octet-stream")},
	"GET /api2/json/admin/datastore/{store}/pxar-file-download": {Declared: pandorest.JSON(), Answers: pandorest.File("application/octet-stream")},
})
