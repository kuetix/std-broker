package transitions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type restTransitions struct {
	workflow.BaseServiceTransition
}

func NewRestTransitions() interfaces.ServiceTransitions { return &restTransitions{} }

const (
	restTimeout  = 15 * time.Second
	restMaxBytes = 8 << 20
)

// Call makes one request to a kqm REST API and unwraps its {success, data,
// error} envelope. It is the CLI's only way onto HTTP, so the console and the
// command line stay two clients of the same API.
//
// config: url (http/https, required), method (default GET), token (bearer),
// body (any JSON value). Answers {status, data}. A transport error, a non-2xx
// status or success=false fails the step with the server's own message.
func (t *restTransitions) Call(config map[string]interface{}) (r domain.FlowStepResult) {
	fail := func(err error) domain.FlowStepResult {
		r.Error, r.StatusCode = err, http.StatusBadGateway
		return r
	}
	url, _ := config["url"].(string)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return fail(fmt.Errorf("rest: url must start with http:// or https://"))
	}
	method, _ := config["method"].(string)
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if b, ok := config["body"]; ok && b != nil {
		raw, err := json.Marshal(b)
		if err != nil {
			return fail(fmt.Errorf("rest: body is not JSON-encodable: %w", err))
		}
		body = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), restTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return fail(err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok, _ := config["token"].(string); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fail(fmt.Errorf("rest: %s %s: %w", method, url, err))
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, restMaxBytes))
	if err != nil {
		return fail(err)
	}
	var env struct {
		Success bool        `json:"success"`
		Data    interface{} `json:"data"`
		Error   interface{} `json:"error"`
		Message string      `json:"message"`
	}
	_ = json.Unmarshal(raw, &env)
	if res.StatusCode >= 300 || !env.Success {
		msg := env.Message
		if s, ok := env.Error.(string); ok && s != "" {
			msg = s
		} else if m, ok := env.Error.(map[string]interface{}); ok {
			if s, _ := m["message"].(string); s != "" {
				msg = s
			}
		}
		if msg == "" {
			msg = http.StatusText(res.StatusCode)
		}
		return fail(fmt.Errorf("%s (HTTP %d)", msg, res.StatusCode))
	}
	r.Success, r.StatusCode = true, http.StatusOK
	r.Response = map[string]interface{}{"status": res.StatusCode, "data": env.Data}
	return
}
