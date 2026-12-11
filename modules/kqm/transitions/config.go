package transitions

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
	cfg "github.com/kuetix/std-broker/config"
)

type configTransitions struct {
	workflow.BaseServiceTransition
}

func NewConfigTransitions() interfaces.ServiceTransitions { return &configTransitions{} }

const (
	localEnvFile = ".env.local" // the file the console edits; main loads it before .env
	baseEnvFile  = ".env"
)

// Describe lists every setting the broker reads at start with its effective value and where that value comes from
// (environment, .env.local, .env or the built-in default). Secrets are only reported as set or not set.
func (t *configTransitions) Describe() (r domain.FlowStepResult) {
	items, err := cfg.Describe(localEnvFile, baseEnvFile)
	if err != nil {
		r.Error, r.StatusCode = err, http.StatusInternalServerError
		return
	}
	raw, _ := json.Marshal(items) // plain JSON types, so the workflow can read every field
	var v []interface{}
	_ = json.Unmarshal(raw, &v)
	r.Success, r.StatusCode = true, http.StatusOK
	r.Response = map[string]interface{}{"items": v, "file": localEnvFile, "restartRequired": true}
	return
}

// Update writes settings into .env.local. config is {values: {KEY: "value" | null}}: null removes the key.
// Nothing is applied to the running process; every one of these settings is read at start.
func (t *configTransitions) Update(config map[string]interface{}) (r domain.FlowStepResult) {
	bad := func(err error) domain.FlowStepResult {
		r.Error, r.StatusCode = err, http.StatusBadRequest
		return r
	}
	vals, ok := config["values"].(map[string]interface{})
	if !ok || len(vals) == 0 {
		return bad(fmt.Errorf("values: an object of KEY: value is required"))
	}
	up := map[string]*string{}
	for k, v := range vals {
		switch x := v.(type) {
		case nil:
			up[k] = nil
		case string:
			s := x
			up[k] = &s
		case bool, float64:
			s := fmt.Sprint(x)
			up[k] = &s
		default:
			return bad(fmt.Errorf("%s: a value must be text, a number, a boolean or null", k))
		}
	}
	changed, err := cfg.Apply(localEnvFile, up)
	if err != nil {
		return bad(err)
	}
	if changed == nil {
		changed = []string{}
	}
	r.Success, r.StatusCode = true, http.StatusOK
	r.Response = map[string]interface{}{"changed": changed, "file": localEnvFile, "restartRequired": len(changed) > 0}
	return
}
