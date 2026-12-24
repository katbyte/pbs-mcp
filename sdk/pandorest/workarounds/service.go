// Package workarounds is what is pbs-mcp's own about generating its client: the one service pandorest generates here, and a named fix for each thing
// Proxmox Backup Server's description of its API gets wrong. The generator itself is github.com/katbyte/pandorest.
package workarounds

import (
	"github.com/katbyte/pandorest/config"
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
)

// Service is the name the description, its definitions and every workaround carry.
const Service = "pbs"

// Services is the one API generated here.
var Services = []config.Service{{
	Name:     Service,
	Package:  "pbs",
	Output:   "sdk/pbs",
	Document: config.ProxmoxDocument,
	// a call has no name of its own in the description, only its path, so a method is named from its HTTP method and path: GET
	// /admin/datastore/{store}/snapshots is GetAdminDatastoreSnapshots
	Naming:     config.PathNaming,
	PathPrefix: "/api2/json",
	// every answer comes wrapped in {"data": ...}, and the client reads through it
	AnswerIn:      "data",
	Auth:          "PBSToken",
	ClientService: "service",
	// 60 reads are described as answering nothing, or anything: their answers are typed from what the live sweep saw the test server answer
	LearnAnswers: true,
	// a value the description does not call optional is always sent, so an index of 0 or notes cleared to "" are sent and not left out
	SendRequired: true,
	// a job's max-depth left out reaches every namespace under its own, and 0 reaches none; a switch that is on unless set is left out when on,
	// so left out is apart from off
	KeepNull: []string{
		"GetAdminPruneAnswer.max-depth", "GetAdminSyncAnswer.max-depth", "GetAdminVerifyAnswer.max-depth",
		"GetAccessUsersAnswer.enable", "GetAccessUsersAnswerTokens.enable", "GetAccessUsersByUseridAnswer.enable", "GetAccessUsersByUseridTokenAnswer.enable", "GetAccessUsersByUseridTokenByTokenNameAnswer.enable",
		"GetAccessTfaAnswerEntries.enable", "GetAccessTfaByUseridAnswer.enable",
		"GetAdminVerifyAnswer.ignore-verified", "GetConfigVerifyAnswer.ignore-verified", "GetConfigVerifyByIdAnswer.ignore-verified",
		"GetConfigMetricsInfluxdbHttpAnswer.enable", "GetConfigMetricsInfluxdbHttpAnswer.verify-tls", "GetConfigMetricsInfluxdbHttpByNameAnswer.enable", "GetConfigMetricsInfluxdbHttpByNameAnswer.verify-tls",
		"GetConfigMetricsInfluxdbUdpAnswer.enable", "GetConfigMetricsInfluxdbUdpByNameAnswer.enable",
		// a standard repository's status is left out when it is not set up at all, and false when it is set up and disabled
		"GetNodesByNodeAptRepositoriesAnswerStandardRepos.status",
		// a one-off prune, verify, sync or tape backup takes max-depth 0 for no namespaces under its own, and left out for all of them
		"PostAdminDatastoreByStorePruneDatastoreRequest.max-depth", "PostAdminDatastoreByStoreVerifyRequest.max-depth", "PostPullRequest.max-depth", "PostPushRequest.max-depth", "PostTapeBackupRequest.max-depth",
	},
}}

// All is every workaround, in the order they are applied.
var All = []pandorest.Workaround{snapshotFiles{}, taskLog, nodeFields, aptDigest{}, downloads, jobRuns, jobDepth, taskStarts, namespaceRemoved, keyMade, backupLog{}}
