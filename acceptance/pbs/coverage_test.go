//go:build acceptance

package pbs_test

// Call coverage: the client records every request the suite makes, and a whole run checks each of the SDK's calls was made at least once. The
// generated tests prove each method builds its request; only a call against a real server proves the server takes it and the method reads what it
// answers, so a call nothing makes is a call nothing has proved.

import (
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pandorest/sweep"
	"github.com/katbyte/pbs-mcp/sdk/pandorest/workarounds"
)

// notCalled are the calls the suite leaves alone, and why. A name here that the suite calls after all fails the run, so the list cannot go stale.
var notCalled = map[string]string{
	"PostNodesByNodeStatus": "it reboots or shuts the server down",

	"GetBackup":        upgrade,
	"GetBackupUpgrade": upgrade,
	"GetReader":        upgrade,
	"GetReaderUpgrade": upgrade,

	"GetBackupUpgradePrevious":           protocol,
	"GetBackupUpgradePreviousBackupTime": protocol,
	"PostBackupUpgradeBlob":              protocol,
	"PostBackupUpgradeDynamicChunk":      protocol,
	"PostBackupUpgradeDynamicClose":      protocol,
	"PostBackupUpgradeDynamicIndex":      protocol,
	"PostBackupUpgradeFinish":            protocol,
	"PostBackupUpgradeFixedChunk":        protocol,
	"PostBackupUpgradeFixedClose":        protocol,
	"PostBackupUpgradeFixedIndex":        protocol,
	"PostBackupUpgradeSpeedtest":         protocol,
	"PutBackupUpgradeDynamicIndex":       protocol,
	"PutBackupUpgradeFixedIndex":         protocol,
	"GetReaderUpgradeChunk":              protocol,
	"GetReaderUpgradeDownload":           protocol,
	"GetReaderUpgradeSpeedtest":          protocol,
}

// protocol is why a step of the backup protocol is left alone: the backup client takes it on a connection already switched over, never as a call.
const protocol = "it is a step of the backup protocol, taken on a connection already switched to it; it is not a call"

// calls is every request the suite's clients sent, for the check at the end of a whole run.
var calls client.Calls

// uncovered is what a whole run left wrong, and how many calls there are: each call nothing made that notCalled does not excuse, and each it excuses
// that was made after all.
func uncovered() (problems []string, total int, err error) {
	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err = svc.In("../..").Resolve()
	if err != nil {
		return nil, 0, err
	}
	defs, err := definitions.Load(svc.Path(svc.Definitions))
	if err != nil {
		return nil, 0, err
	}

	return sweep.NeverCalled(defs, calls.Seen(), notCalled), len(defs.Operations()), nil
}
