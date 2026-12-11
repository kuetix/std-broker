package modules

import (
	di "github.com/kuetix/container"

	reqlimitModules "github.com/kuetix/reqlimit/modules"
	stdAiModules "github.com/kuetix/std-ai/modules"
	stdAuthModules "github.com/kuetix/std-auth/modules"
	stdCoreModules "github.com/kuetix/std-core/modules"
	stdDecisionModules "github.com/kuetix/std-decision/modules"
	stdFsModules "github.com/kuetix/std-fs/modules"
	stdGatewayModules "github.com/kuetix/std-gateway/modules"
	stdHttpModules "github.com/kuetix/std-http/modules"
	stdJsondbModules "github.com/kuetix/std-jsondb/modules"
	stdKahadbModules "github.com/kuetix/std-kahadb/modules"
)

func init() {
	di.Boot()
}

// Enable registers every package the broker is composed from. The broker's
// own Go surface is a handful of tiny leaves in modules/kqm (clock, ids,
// destination, json, list, value, env, scheduler, flow); everything else is a
// std-* package. Storage is std-kahadb - no external server.
func Enable() {
	stdCoreModules.Enable()
	stdHttpModules.Enable()
	stdAuthModules.Enable()
	stdKahadbModules.Enable()
	stdJsondbModules.Enable()
	stdFsModules.Enable()
	stdDecisionModules.Enable()
	reqlimitModules.Enable()
	stdAiModules.Enable()
	stdGatewayModules.Enable()
}

// Shutdown checkpoints and closes the journal so the next start replays nothing.
func Shutdown() error {
	_ = stdGatewayModules.Shutdown() // listeners first: they call the store through the REST API
	return stdKahadbModules.Shutdown()
}
