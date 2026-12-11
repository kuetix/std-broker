package transitions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type agentTransitions struct {
	workflow.BaseServiceTransition
}

func NewAgentTransitions() interfaces.ServiceTransitions { return &agentTransitions{} }

// The console manages servers through kqm-agent (cmd/agent), a supervisor on each host: a broker cannot start
// itself after it stops. KQM_AGENT_URL and KQM_AGENT_TOKEN say where it is and how to authenticate. Each call
// here maps to exactly one agent route; nothing the caller sends becomes part of the path except a validated node
// name, so this cannot be used to reach other agent routes.

var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
var agentActions = map[string]bool{"start": true, "stop": true, "restart": true, "kill": true}

func agentCall(method, path string, body interface{}) (r domain.FlowStepResult) {
	fail := func(code int, err error) domain.FlowStepResult {
		r.Error, r.StatusCode = err, code
		return r
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("KQM_AGENT_URL")), "/")
	token := os.Getenv("KQM_AGENT_TOKEN")
	if base == "" || token == "" {
		return fail(http.StatusServiceUnavailable, fmt.Errorf("no agent is configured: set KQM_AGENT_URL and KQM_AGENT_TOKEN (see kqm-agent)"))
	}
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fail(http.StatusServiceUnavailable, fmt.Errorf("KQM_AGENT_URL must be an http(s) URL"))
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fail(http.StatusBadRequest, err)
		}
		rd = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second) // a restart waits for the node to stop
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return fail(http.StatusBadGateway, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fail(http.StatusBadGateway, fmt.Errorf("the agent is not reachable: %w", err))
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	var env struct {
		Success bool        `json:"success"`
		Data    interface{} `json:"data"`
		Errors  []string    `json:"errors"`
	}
	_ = json.Unmarshal(raw, &env)
	if res.StatusCode >= 300 || !env.Success {
		msg := strings.Join(env.Errors, "; ")
		if msg == "" {
			msg = http.StatusText(res.StatusCode)
		}
		code := res.StatusCode
		if code == http.StatusUnauthorized {
			code, msg = http.StatusBadGateway, "the agent refused the token (KQM_AGENT_TOKEN does not match)"
		}
		return fail(code, fmt.Errorf("%s", msg))
	}
	r.Success, r.StatusCode = true, http.StatusOK
	r.Response = env.Data
	return
}

// List reports every node the agent manages with its process state.
func (t *agentTransitions) List() domain.FlowStepResult { return agentCall("GET", "/v1/nodes", nil) }

// Action is start | stop | restart | kill for one node. The agent answers at once; the process follows.
func (t *agentTransitions) Action(name, action string) domain.FlowStepResult {
	if !agentName.MatchString(name) || !agentActions[action] {
		return domain.FlowStepResult{Error: fmt.Errorf("a node name and one of start, stop, restart, kill are required"), StatusCode: http.StatusBadRequest}
	}
	return agentCall("POST", "/v1/nodes/"+name+"/"+action, nil)
}

// Logs returns the tail of a node's log.
func (t *agentTransitions) Logs(name string, lines int) domain.FlowStepResult {
	if !agentName.MatchString(name) {
		return domain.FlowStepResult{Error: fmt.Errorf("a node name is required"), StatusCode: http.StatusBadRequest}
	}
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	return agentCall("GET", fmt.Sprintf("/v1/nodes/%s/logs?lines=%d", name, lines), nil)
}

// Create defines a new node on the agent's host (stopped; start it afterwards).
func (t *agentTransitions) Create(config map[string]interface{}) domain.FlowStepResult {
	return agentCall("POST", "/v1/nodes", config)
}

// Delete removes a stopped node's definition; purge also deletes its data directory.
func (t *agentTransitions) Delete(name string, purge bool) domain.FlowStepResult {
	if !agentName.MatchString(name) {
		return domain.FlowStepResult{Error: fmt.Errorf("a node name is required"), StatusCode: http.StatusBadRequest}
	}
	q := ""
	if purge {
		q = "?purge=true"
	}
	return agentCall("DELETE", "/v1/nodes/"+name+q, nil)
}
