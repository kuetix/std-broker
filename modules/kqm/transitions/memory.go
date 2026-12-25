package transitions

import (
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/kuetix/engine/engine/domain"
	"github.com/kuetix/engine/engine/domain/interfaces"
	"github.com/kuetix/engine/engine/workflow"
)

type memoryTransitions struct {
	workflow.BaseServiceTransition
}

func NewMemoryTransitions() interfaces.ServiceTransitions { return &memoryTransitions{} }

// rssBytes is the resident set size of this process as the operating system sees it (what a container limit or the
// OOM killer counts), 0 when it cannot be read. Go's own numbers below are always smaller: they do not include
// memory the runtime holds but has not returned, stacks of the OS threads, or mapped files.
func rssBytes() uint64 {
	if b, err := os.ReadFile("/proc/self/statm"); err == nil { // Linux
		if f := strings.Fields(string(b)); len(f) > 1 {
			if pages, err := strconv.ParseUint(f[1], 10, 64); err == nil {
				return pages * uint64(os.Getpagesize())
			}
		}
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output() // macOS, BSD
	if err != nil {
		return 0
	}
	kb, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	return kb * 1024
}

func snapshot() map[string]interface{} {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	limit := debug.SetMemoryLimit(-1) // a negative value only reads the limit
	var lastGC interface{}
	if m.LastGC > 0 {
		lastGC = time.Unix(0, int64(m.LastGC)).UTC().Format(time.RFC3339)
	}
	return map[string]interface{}{
		"at":             time.Now().UTC().Format(time.RFC3339),
		"rss":            rssBytes(),
		"heapInUse":      m.HeapInuse,    // spans holding live and not yet collected objects
		"heapAlloc":      m.HeapAlloc,    // bytes of allocated objects (live + garbage not yet swept)
		"heapIdle":       m.HeapIdle,     // spans the runtime holds with nothing in them
		"heapReleased":   m.HeapReleased, // of those, returned to the OS
		"heapObjects":    m.HeapObjects,
		"stackInUse":     m.StackInuse,
		"sys":            m.Sys, // everything the Go runtime has obtained from the OS
		"nextGC":         m.NextGC,
		"gcCount":        m.NumGC,
		"gcForced":       m.NumForcedGC,
		"gcPauseTotalMs": float64(m.PauseTotalNs) / 1e6,
		"gcCpuFraction":  m.GCCPUFraction,
		"lastGC":         lastGC,
		"goroutines":     runtime.NumGoroutine(),
		"cpus":           runtime.GOMAXPROCS(0),
		// a limit of math.MaxInt64 means GOMEMLIMIT is not set
		"memoryLimit": func() interface{} {
			if limit == int64(^uint64(0)>>1) {
				return nil
			}
			return limit
		}(),
		"goVersion": runtime.Version(),
	}
}

// Stats reports how much memory this process uses, from the operating system's view (rss) and the Go runtime's.
func (t *memoryTransitions) Stats() (r domain.FlowStepResult) {
	r.Success, r.StatusCode, r.Response = true, http.StatusOK, snapshot()
	return
}

// GC runs a full garbage collection and asks the runtime to give free memory back to the OS, then reports the
// numbers before and after. It briefly pauses the process (a stop-the-world phase of the collector), so it is a
// manual tool, not something to loop on.
func (t *memoryTransitions) GC() (r domain.FlowStepResult) {
	before := snapshot()
	start := time.Now()
	debug.FreeOSMemory() // runs a collection first, then returns memory to the OS
	after := snapshot()
	r.Success, r.StatusCode = true, http.StatusOK
	r.Response = map[string]interface{}{
		"before": before, "after": after,
		"tookMs": float64(time.Since(start).Microseconds()) / 1000,
	}
	return
}
