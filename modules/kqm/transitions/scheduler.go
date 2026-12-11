package transitions

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/kuetix/engine"
	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type schedulerTransitions struct {
	workflow.BaseServiceTransition
}

func NewSchedulerTransitions() interfaces.ServiceTransitions { return &schedulerTransitions{} }

var (
	schedMu  sync.Mutex
	schedule = map[string]struct{}{}
)

// Every starts a background ticker that runs the named workflow every
// `seconds` seconds. It is the broker's only timer: the in-flight/expiry
// sweeper and the keepalive monitor are WSL workflows, this just fires them.
// Idempotent per workflow name, so a restarted startup never doubles up.
func (t *schedulerTransitions) Every(workflowPath string, seconds int) (r domain.FlowStepResult) {
	if seconds < 1 || workflowPath == "" {
		r.Error = fmt.Errorf("scheduler.Every: need workflowPath and seconds >= 1")
		r.StatusCode = http.StatusBadRequest
		return
	}
	schedMu.Lock()
	_, running := schedule[workflowPath]
	schedule[workflowPath] = struct{}{}
	schedMu.Unlock()

	if !running {
		opts := t.Ctx.Engine.GetApplication().Env.Options
		go func() {
			tick := time.NewTicker(time.Duration(seconds) * time.Second)
			defer tick.Stop()
			for range tick.C {
				engine.RunWorkflow("production", &domain.Options{
					EngineName: "kqm-scheduler",
					ConfigName: "engine",
					Quiet:      true,
					Amount:     1,
					Retry:      1,
					Workflow:   workflowPath,
					Version:    opts.Version,
					BuildTime:  opts.BuildTime,
					LogPath:    opts.LogPath,
					Config:     opts.Config,
					Settings:   opts.Settings,
					Context:    map[string]interface{}{"scheduled": true},
				})
			}
		}()
	}
	r.Success = true
	r.StatusCode = http.StatusOK
	r.Response = map[string]interface{}{"workflow": workflowPath, "seconds": seconds, "started": !running}
	return
}
