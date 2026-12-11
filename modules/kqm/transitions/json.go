package transitions

import (
	"encoding/json"
	"net/http"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type jsonTransitions struct {
	workflow.BaseServiceTransition
}

func NewJsonTransitions() interfaces.ServiceTransitions { return &jsonTransitions{} }

// Encode renders any WSL value as JSON text (for non-persistent message
// bodies kept as a Redis string, and for journal lines).
func (t *jsonTransitions) Encode(value interface{}) (r domain.FlowStepResult) {
	b, err := json.Marshal(value)
	if err != nil {
		r.Error = err
		r.StatusCode = http.StatusBadRequest
		return
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"text": string(b)}
	return
}

// Decode parses JSON text. Bad input is reported as valid=false rather than
// as a step error (a corrupt stored message must not 500 the whole poll).
func (t *jsonTransitions) Decode(text string) (r domain.FlowStepResult) {
	var v interface{}
	err := json.Unmarshal([]byte(text), &v)
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"valid": err == nil, "value": v}
	return
}
