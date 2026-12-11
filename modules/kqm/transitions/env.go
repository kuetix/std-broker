package transitions

import (
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type envTransitions struct {
	workflow.BaseServiceTransition
}

func NewEnvTransitions() interfaces.ServiceTransitions { return &envTransitions{} }

// Configured reports whether at least one of the comma-separated environment
// variables is set. Only a boolean leaves - never the value - so a workflow can
// gate an optional integration (an LLM call) without touching the secret.
func (t *envTransitions) Configured(names string) (r domain.FlowStepResult) {
	set := false
	for _, n := range strings.Split(names, ",") {
		if strings.TrimSpace(os.Getenv(strings.TrimSpace(n))) != "" {
			set = true
		}
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"configured": set}
	return
}

// MinSecretLen is the shortest password accepted from the environment.
const MinSecretLen = 8

// Secret reads a password from an environment variable, for provisioning.
//
// set      -> the value (at least MinSecretLen characters, else a step error)
// unset    -> in development (APP_ENV=development, or KQM_ALLOW_DEV_PASSWORDS=1)
//
//	the devDefault, with a loud warning on stderr; anywhere else a
//	step error, so a production broker never starts with a password
//	that is written in the source.
//
// Answers {value, source} where source is "env" or "dev-default". The value
// is the secret: pass it straight to a hashing step and never log it.
func (t *envTransitions) Secret(name, devDefault string) (r domain.FlowStepResult) {
	name = strings.TrimSpace(name)
	fail := func(err error) domain.FlowStepResult {
		r.Error, r.StatusCode = err, http.StatusInternalServerError
		return r
	}
	if name == "" {
		return fail(fmt.Errorf("env.Secret: name is required"))
	}
	ok := func(v, src string) domain.FlowStepResult {
		r.Success, r.StatusCode = true, http.StatusOK
		r.Response = map[string]interface{}{"value": v, "source": src}
		return r
	}
	if v := os.Getenv(name); v != "" {
		if len(v) < MinSecretLen {
			return fail(fmt.Errorf("%s must be at least %d characters", name, MinSecretLen))
		}
		return ok(v, "env")
	}
	dev := os.Getenv("APP_ENV") == "development" || os.Getenv("KQM_ALLOW_DEV_PASSWORDS") == "1"
	if !dev || devDefault == "" {
		return fail(fmt.Errorf("%s is not set: it is required to create this user (set it, or APP_ENV=development / KQM_ALLOW_DEV_PASSWORDS=1 to use the development default)", name))
	}
	fmt.Fprintf(os.Stderr, "WARNING: %s is not set; using the development default password. Never expose this broker like that.\n", name)
	return ok(devDefault, "dev-default")
}
