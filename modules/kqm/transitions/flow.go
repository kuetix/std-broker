package transitions

import (
	"net/http"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type flowTransitions struct {
	workflow.BaseServiceTransition
}

func NewFlowTransitions() interfaces.ServiceTransitions { return &flowTransitions{} }

// Call runs another workflow inside the caller's session (shared context: its
// aliases, $json, $headers, $url are all visible to the callee, and the
// callee's aliases to whatever runs next). It is the broker's BrokerFilter
// chain primitive - the engine's own orchestration.RunWorkflow has a
// (map, error) signature a workflow action can't be bound to.
//
// The argument is called `target`, not `name`: an HTTP route's {name} path
// variable is bound into the session as `name` and would silently override it.
//
// A callee that ends `end fail` is NOT a step error here: it reports
// ok=false with the status/body it chose, so the caller branches with
// `on success when !$x.ok` instead of tripping the engine's fatal-error path.
func (t *flowTransitions) Call(p *workflow.WorkerSessionContext, target string) (r domain.FlowStepResult) {
	// The engine only fills its WorkflowConfig from an ini [workflow.*]
	// section; an HTTP-started run has none, and the runner refuses an empty
	// config name. Hand it one derived from the callee instead.
	// Always synthesized from the callee: reusing the caller's own config
	// (what a nested Call would otherwise inherit) points the run at the
	// wrong workflow.
	cfg := domain.WorkflowConfigItem{Name: target, Path: target, Amount: 1, Retry: 1}
	wctx := p.WorkflowContext.Context()
	// NOTE: deliberately no ctx["Parent"] here. Setting it makes the engine
	// re-enter the caller's own state inside the callee (the Call runs twice,
	// recursively), which doubled every side effect of a nested Call.
	responses, _ := workflow.ExecuteWorkflow(cfg, p.Engine.GetApplication(), target, wctx, p.Engine.GetResolvers())
	var err error

	ok := err == nil
	status := http.StatusOK
	var body interface{}
	msg := ""
	for _, resp := range responses {
		if resp == nil {
			continue
		}
		if resp.IsError() {
			ok = false
			if resp.Error != nil {
				for _, issue := range resp.Error.Errors() {
					if msg != "" {
						msg += "; "
					}
					msg += issue.Error()
				}
			}
		}
		if resp.StatusCode != 0 {
			status = resp.StatusCode
		}
		if resp.Response != nil {
			body = resp.Response
		}
	}
	if status >= http.StatusBadRequest {
		ok = false
	}

	if err != nil {
		msg = err.Error()
		if status < http.StatusBadRequest {
			status = http.StatusInternalServerError
		}
	}

	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{
		"ok":         ok,
		"statusCode": status,
		"body":       body,
		"error":      msg,
	}
	return
}
