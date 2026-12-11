package transitions

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type idsTransitions struct {
	workflow.BaseServiceTransition
}

func NewIdsTransitions() interfaces.ServiceTransitions { return &idsTransitions{} }

// New mints "<prefix>-<uuid>". The prefix is part of the contract: message
// ids start with "P-" (persistent, body lives in the jsondb message store) or
// "N-" (non-persistent, body lives in Redis only) so a reader can tell which
// store holds a message without a lookup.
func (t *idsTransitions) New(prefix string) (r domain.FlowStepResult) {
	r.Success = true
	r.StatusCode = http.StatusOK
	id := uuid.NewString()
	if prefix != "" {
		id = strings.TrimRight(prefix, "-") + "-" + id
	}
	r.Response = map[string]interface{}{"id": id}
	return
}
