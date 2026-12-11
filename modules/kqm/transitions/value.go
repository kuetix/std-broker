package transitions

import (
	"net/http"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type valueTransitions struct {
	workflow.BaseServiceTransition
}

func NewValueTransitions() interfaces.ServiceTransitions { return &valueTransitions{} }

// Of binds its argument to an alias. Sub-workflows take their inputs from
// aliases in the shared session, so a caller builds an input object with
// `action kqm/value.Of(payload: {...}) as msg` and the callee reads $msg.field.
func (t *valueTransitions) Of(payload interface{}) (r domain.FlowStepResult) {
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = payload
	return
}
