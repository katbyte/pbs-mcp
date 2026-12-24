// Command pandorest generates sdk/pbs from the description Proxmox Backup Server publishes of its API, with github.com/katbyte/pandorest: the
// description is imported into definitions under api-defs, fixing what it gets wrong on the way (see workarounds), and the client is written from those.
//
// It is run from the repository root, as the make targets do:
//
//	go run ./sdk/pandorest import     # the description -> api-defs/pbs-<version>/
//	go run ./sdk/pandorest generate   # the definitions -> sdk/pbs
//	go run ./sdk/pandorest diff       # what a refreshed description changes
//	go run ./sdk/pandorest check      # the definitions match the description, and every call has a method
package main

import (
	"github.com/katbyte/pandorest"
	"github.com/katbyte/pbs-mcp/sdk/pandorest/workarounds"
)

func main() {
	pandorest.Main(config())
}

// config is what pbs-mcp generates its client from.
func config() pandorest.Config {
	return pandorest.Config{Services: workarounds.Services, Workarounds: workarounds.All}
}
