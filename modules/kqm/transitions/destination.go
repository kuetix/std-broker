package transitions

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type destinationTransitions struct {
	workflow.BaseServiceTransition
}

func NewDestinationTransitions() interfaces.ServiceTransitions { return &destinationTransitions{} }

// Names are dotted ActiveMQ-style paths: "orders.eu.new". "*" matches one
// segment and ">" matches the rest, but only in a subscription pattern.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9_\-]+(\.[A-Za-z0-9_\-*>]+)*$`)

// Parse validates a destination (kind "queue" or "topic") and derives its
// canonical key. It never fails the step on bad input - it reports valid=false
// so the workflow can answer 400 instead of hitting the engine's fatal-error
// path.
func (t *destinationTransitions) Parse(kind string, name string) (r domain.FlowStepResult) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	kind = strings.TrimSuffix(kind, "s") // accept /queues and /queue
	wildcard := strings.ContainsAny(name, "*>")
	valid := (kind == "queue" || kind == "topic") && len(name) > 0 && len(name) <= 200 && nameRe.MatchString(name)
	if wildcard && kind != "topic" {
		valid = false
	}
	if strings.Contains(name, ">") && !strings.HasSuffix(name, ">") {
		valid = false
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{
		"valid":    valid,
		"kind":     kind,
		"name":     name,
		"wildcard": wildcard,
		"key":      kind + ":" + name,
		"advisory": strings.HasPrefix(name, "ActiveMQ.Advisory."),
	}
	return
}

// Split undoes Parse's "kind:name" key (the member format of kqm:destinations).
func (t *destinationTransitions) Split(ref string) (r domain.FlowStepResult) {
	kind, name, _ := strings.Cut(ref, ":")
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"kind": kind, "name": name}
	return
}

// Match reports whether a concrete topic name matches a subscription pattern
// ("*" = exactly one segment, ">" = one or more trailing segments).
func (t *destinationTransitions) Match(pattern string, subject string) (r domain.FlowStepResult) {
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"matched": matchPattern(pattern, subject)}
	return
}

func matchPattern(pattern, subject string) bool {
	p := strings.Split(pattern, ".")
	n := strings.Split(subject, ".")
	for i, seg := range p {
		if seg == ">" {
			return i == len(p)-1 && len(n) > i
		}
		if i >= len(n) {
			return false
		}
		if seg != "*" && seg != n[i] {
			return false
		}
	}
	return len(p) == len(n)
}
