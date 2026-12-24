package workarounds

import (
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
)

// digest is the field a config read sends to be handed back with a change, so a change made meanwhile is not overwritten.
var digest = &openapi.Schema{Type: openapi.TypeString, Description: "The SHA-256 of the configuration as read, to send back with a change so one made meanwhile is not overwritten."}

// nodeFields adds what the server's DNS and network settings answer and their descriptions leave out.
var nodeFields = pandorest.UndeclaredProperties(pandorest.About{
	Name:    Service + "-node-fields",
	Service: Service,
	Bug:     "GET /nodes/{node}/dns answers options, the lines of resolv.conf besides its servers and search domain; GET /nodes/{node}/network answers each interface's iface and the digest of the settings; GET /nodes/{node}/network/{iface} answers the digest too. None is declared, so each was dropped.",
}, map[string]map[string]*openapi.Schema{
	"GET /api2/json/nodes/{node}/dns": {
		"options": {Type: openapi.TypeString, Description: "The rest of resolv.conf: its comments and options lines."},
	},
	"GET /api2/json/nodes/{node}/network []": {
		"digest": digest,
		"iface":  {Type: openapi.TypeString, Description: "The interface's name, as name gives it."},
	},
	"GET /api2/json/nodes/{node}/network/{iface}": {
		"digest": digest,
	},
})
