package transitions

import (
	"net/http"
	"time"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type clockTransitions struct {
	workflow.BaseServiceTransition
}

func NewClockTransitions() interfaces.ServiceTransitions { return &clockTransitions{} }

// Now returns the broker clock: unix milliseconds plus an RFC3339 timestamp.
// WSL has no clock builtin, and every deadline in the broker (message expiry,
// in-flight redelivery, keepalive) is computed from this one source.
func (t *clockTransitions) Now() (r domain.FlowStepResult) {
	n := time.Now().UTC()
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{
		"ms":  n.UnixMilli(),
		"iso": n.Format(time.RFC3339Nano),
		"day": n.Format("2006-01-02"),
	}
	return
}

// Plus returns ms + deltaMs (deadline arithmetic stays out of the workflow so
// int/float promotion can never turn a deadline into a float score).
func (t *clockTransitions) Plus(ms int64, deltaMs int64) (r domain.FlowStepResult) {
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"ms": ms + deltaMs}
	return
}
