package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// jobDepth lets a job's max-depth be read as left out, which is apart from 0: with it the SDK holds the field as a pointer (see KeepNull).
var jobDepth = pandorest.UndeclaredNulls(pandorest.About{
	Name:    Service + "-job-depth",
	Service: Service,
	Bug:     "GET /admin/prune, /admin/sync and /admin/verify leave a job's max-depth out when the job reaches every namespace under its own, and give 0 when it reaches none; the description does not say it may be absent, so the two read the same.",
}, "GET /api2/json/admin/prune [].max-depth", "GET /api2/json/admin/sync [].max-depth", "GET /api2/json/admin/verify [].max-depth")
