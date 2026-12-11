package transitions

import (
	"fmt"
	"net/http"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type listTransitions struct {
	workflow.BaseServiceTransition
}

func NewListTransitions() interfaces.ServiceTransitions { return &listTransitions{} }

// Pluck turns the per-iteration results of a `foreach` over kqm/flow.Call
// into a flat list: for every item whose call succeeded and whose body holds
// a non-empty `field`, it keeps body[field]. Items that delivered nothing
// (empty queue slot, expired message) simply drop out, which WSL has no
// filter expression for.
func (t *listTransitions) Pluck(items []interface{}, field string) (r domain.FlowStepResult) {
	out := make([]interface{}, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]interface{})
		if !ok {
			continue
		}
		if good, _ := m["ok"].(bool); !good {
			continue
		}
		body, ok := m["body"].(map[string]interface{})
		if !ok {
			continue
		}
		// nil and "" both mean "this slot produced nothing" (the engine turns
		// a literal null into the string "null", so WSL callers use "").
		if v, ok := body[field]; ok && v != nil && v != "" {
			out = append(out, v)
		}
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"items": out, "count": len(out)}
	return
}

// Where keeps the items (maps) whose `field` equals `equals` (compared as
// text). WSL has no list filter expression, so the admin views use this.
func (t *listTransitions) Where(items []interface{}, field string, equals interface{}) (r domain.FlowStepResult) {
	out := make([]interface{}, 0, len(items))
	for _, it := range items {
		if m, ok := it.(map[string]interface{}); ok && fmt.Sprint(m[field]) == fmt.Sprint(equals) {
			out = append(out, it)
		}
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"items": out, "count": len(out)}
	return
}

// Reverse returns the items (a list of strings or of any values) in the
// opposite order.
func (t *listTransitions) Reverse(items interface{}) (r domain.FlowStepResult) {
	var in []interface{}
	switch x := items.(type) {
	case []interface{}:
		in = x
	case []string:
		for _, s := range x {
			in = append(in, s)
		}
	}
	out := make([]interface{}, len(in))
	for i, it := range in {
		out[len(in)-1-i] = it
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"items": out, "count": len(out)}
	return
}
