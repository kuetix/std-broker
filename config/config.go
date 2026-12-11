// Package config describes every setting the broker reads at start, shows where each effective value comes from,
// and edits the one file this process owns (.env.local). Nothing here applies a change to a running process: all
// of these settings are read once at boot, so a change takes effect after a restart.
//
// Precedence at boot (set by main, unchanged here): real environment > .env.local > .env > built-in default.
// A key that the real environment sets cannot be overridden from the file, and Describe says so.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Kind string

const (
	String   Kind = "string"
	Int      Kind = "int"
	Bool     Kind = "bool"
	Enum     Kind = "enum"
	Duration Kind = "duration"
	Address  Kind = "address" // host:port or :port; empty may mean "disabled", see Setting.EmptyOff
	Path     Kind = "path"
	Secret   Kind = "secret" // never returned, only replaced
	Peers    Kind = "peers"  // id=host:port,id=host:port
)

type Setting struct {
	Key      string   `json:"key"`
	Group    string   `json:"group"`
	Label    string   `json:"label"`
	Help     string   `json:"help"`
	Kind     Kind     `json:"kind"`
	Default  string   `json:"default"`
	Options  []string `json:"options,omitempty"`
	Min      int      `json:"min,omitempty"`
	Max      int      `json:"max,omitempty"`
	EmptyOff bool     `json:"emptyOff,omitempty"` // an empty value turns the feature off (listeners)
}

// Settings is the catalogue, in display order.
var Settings = []Setting{
	{Key: "APP_ENV", Group: "Server", Label: "Environment", Kind: Enum, Options: []string{"", "development", "production"}, Help: "development allows the built-in dev passwords and JWT secret (never expose such a broker)."},
	{Key: "KQM_PORT", Group: "Server", Label: "REST / console port", Kind: Int, Default: "8161", Min: 1, Max: 65535, Help: "HTTP port for the REST API and the admin console."},
	{Key: "KQM_CONSOLE", Group: "Server", Label: "Serve the console", Kind: Bool, Default: "true", Help: "Serve this console at /console/ on the REST port."},
	{Key: "KQM_STOMP", Group: "Protocols", Label: "STOMP address", Kind: Address, Default: ":61613", EmptyOff: true, Help: "Empty disables STOMP."},
	{Key: "KQM_AMQP", Group: "Protocols", Label: "AMQP 1.0 address", Kind: Address, Default: ":5672", EmptyOff: true, Help: "Empty disables AMQP."},
	{Key: "KQM_WS", Group: "Protocols", Label: "STOMP over WebSocket address", Kind: Address, Default: ":61614", EmptyOff: true, Help: "Empty disables the WebSocket adapter."},
	{Key: "KQM_MQTT", Group: "Protocols", Label: "MQTT address", Kind: Address, Default: ":1883", EmptyOff: true, Help: "Empty disables MQTT."},
	{Key: "JWT_SECRET", Group: "Security", Label: "JWT signing secret", Kind: Secret, Min: 16, Help: "Must be identical on every node of a cluster. Changing it signs every user out."},
	{Key: "JWT_ALLOW_DEV_SECRET", Group: "Security", Label: "Allow the development JWT secret", Kind: Bool, Default: "false", Help: "Development only."},
	{Key: "KQM_ADMIN_PASSWORD", Group: "Security", Label: "Initial admin password", Kind: Secret, Min: 8, Help: "Read only while the admin account is first created. Afterwards change it from the console (Password)."},
	{Key: "KQM_APP_PASSWORD", Group: "Security", Label: "Initial app password", Kind: Secret, Min: 8, Help: "Read only while the app account is first created."},
	{Key: "KQM_ALLOW_DEV_PASSWORDS", Group: "Security", Label: "Allow development default passwords", Kind: Bool, Default: "false", Help: "Development only."},
	{Key: "KAHADB_DIR", Group: "Storage (kahadb)", Label: "Data directory", Kind: Path, Default: "./data/kahadb", Help: "Journal and checkpoint. One process owns it."},
	{Key: "KAHADB_SYNC", Group: "Storage (kahadb)", Label: "Fsync mode", Kind: Enum, Options: []string{"interval", "always", "never"}, Default: "interval", Help: "always: nothing acknowledged is ever lost; interval: up to ~100 ms on a crash; never: only for replicated clusters (the Raft log is the durable copy)."},
	{Key: "KAHADB_MAX_FILE_MB", Group: "Storage (kahadb)", Label: "Journal file size (MiB)", Kind: Int, Default: "16", Min: 1, Max: 4096, Help: "A journal file is rotated at this size."},
	{Key: "KAHADB_LOCK_WAIT", Group: "Storage (kahadb)", Label: "Directory lock wait", Kind: String, Default: "0", Help: "0 fails if another process owns the directory; a duration (30s) or forever waits (standby node)."},
	{Key: "JSONDB_PATH", Group: "Storage (kahadb)", Label: "Legacy user store path", Kind: Path, Help: "Only read to migrate accounts from an older install; leave empty otherwise."},
	{Key: "KQM_STANDBY", Group: "High availability", Label: "Standby (active/passive)", Kind: Bool, Default: "false", Help: "Wait for the data directory to be released by the active node, then take over. Mutually exclusive with a cluster id."},
	{Key: "KQM_CLUSTER_ID", Group: "High availability", Label: "Cluster node id", Kind: String, Help: "Makes this node a member of a replicated (Raft) cluster. Must be one of the ids in the peer list."},
	{Key: "KQM_CLUSTER_JOIN", Group: "High availability", Label: "Join a running cluster", Kind: Bool, Default: "false", Help: "Start without bootstrapping: the peer list holds only this node and the leader adds it (Cluster > Add node)."},
	{Key: "KQM_PEERS", Group: "High availability", Label: "Cluster peers", Kind: Peers, Help: "id=host:raft-port for every node, identical everywhere, at least 3: n1=kqm-1:7000,n2=kqm-2:7000,n3=kqm-3:7000"},
	{Key: "KQM_RAFT_BIND", Group: "High availability", Label: "Raft listen address", Kind: Address, Default: ":7000", Help: "Where this node listens for Raft traffic."},
	{Key: "KQM_CLUSTER_DIR", Group: "High availability", Label: "Cluster data directory", Kind: Path, Default: "data/cluster", Help: "Raft log and snapshots."},
	{Key: "KQM_BRIDGES", Group: "High availability", Label: "Bridges file", Kind: Path, Help: "JSON file declaring static bridges to other brokers; empty = none."},
	{Key: "KQM_AGENT_URL", Group: "Server management", Label: "Agent URL", Kind: String, Help: "Where kqm-agent runs (e.g. http://127.0.0.1:8170). The console starts, stops and restarts nodes through it."},
	{Key: "KQM_AGENT_TOKEN", Group: "Server management", Label: "Agent token", Kind: Secret, Min: 16, Help: "Shared secret the agent expects as a bearer token."},
	{Key: "REQLIMIT_ENABLED", Group: "Admission control", Label: "Enabled", Kind: Bool, Default: "true", Help: "Per-caller rate limit and adaptive concurrency limit in front of the API."},
	{Key: "REQLIMIT_USER_RATE_PER_SEC", Group: "Admission control", Label: "Requests per second per user", Kind: Int, Min: 1, Max: 1000000, Help: "Token-bucket refill rate."},
	{Key: "REQLIMIT_USER_BURST", Group: "Admission control", Label: "Burst per user", Kind: Int, Min: 1, Max: 1000000, Help: "Token-bucket size."},
	{Key: "REQLIMIT_MIN_CONCURRENCY", Group: "Admission control", Label: "Minimum concurrency", Kind: Int, Min: 1, Max: 100000, Help: "Floor of the adaptive concurrency limit."},
	{Key: "REQLIMIT_MAX_CONCURRENCY", Group: "Admission control", Label: "Maximum concurrency", Kind: Int, Min: 1, Max: 100000, Help: "Ceiling of the adaptive concurrency limit."},
	{Key: "REQLIMIT_MAX_TRACKED_USERS", Group: "Admission control", Label: "Tracked users", Kind: Int, Min: 1, Max: 10000000, Help: "How many callers are rate-limited individually."},
	{Key: "REQLIMIT_BUCKET_TTL", Group: "Admission control", Label: "Idle bucket lifetime", Kind: Duration, Help: "How long an idle caller's bucket is kept, e.g. 10m."},
	{Key: "DECISION_RULESET_DIR", Group: "Decisions", Label: "Ruleset directory", Kind: Path, Help: "Where the broker's decision rulesets are read from."},
	{Key: "AI_API_KEY", Group: "Diagnose (AI)", Label: "API key", Kind: Secret, Help: "Enables Overview > Diagnose."},
	{Key: "AI_BASE_URL", Group: "Diagnose (AI)", Label: "Base URL", Kind: String, Help: "Leave empty for the default provider endpoint."},
	{Key: "AI_MODEL", Group: "Diagnose (AI)", Label: "Model", Kind: String, Help: "Model name for Diagnose."},
}

var (
	capMu   sync.Mutex
	fromEnv map[string]bool
)

// CaptureEnv records which keys the real environment already sets. Call it first thing in main, before .env
// files are loaded: afterwards the two are indistinguishable.
func CaptureEnv() {
	capMu.Lock()
	defer capMu.Unlock()
	fromEnv = map[string]bool{}
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			fromEnv[kv[:i]] = true
		}
	}
}

var (
	rtMu         sync.Mutex
	runtimeFlags = map[string]string{}
)

// SetFlag records that the process was started with a command-line flag for key. A flag beats the environment and
// the files, so Describe reports it as the effective value (source "flag") instead of the value it would
// otherwise find.
func SetFlag(key, value string) {
	rtMu.Lock()
	defer rtMu.Unlock()
	runtimeFlags[key] = value
}

// Item is one setting as the console shows it.
type Item struct {
	Setting
	Value      string `json:"value"`      // effective value; empty for secrets
	Set        bool   `json:"set"`        // a value is configured somewhere (the only thing shown for a secret)
	Source     string `json:"source"`     // flag | env | .env.local | .env | default
	FileValue  string `json:"fileValue"`  // what .env.local holds (empty for secrets or when absent)
	InFile     bool   `json:"inFile"`     // .env.local has this key
	Overridden bool   `json:"overridden"` // the real environment wins over .env.local: an edit will not take effect
}

// Describe lists every setting with its effective value and origin. local and base are the .env.local and .env paths.
func Describe(local, base string) ([]Item, error) {
	lf, err := readEnvFile(local)
	if err != nil {
		return nil, err
	}
	bf, err := readEnvFile(base)
	if err != nil {
		return nil, err
	}
	capMu.Lock()
	env := fromEnv
	capMu.Unlock()
	rtMu.Lock()
	flags := map[string]string{}
	for k, v := range runtimeFlags {
		flags[k] = v
	}
	rtMu.Unlock()
	out := make([]Item, 0, len(Settings))
	for _, s := range Settings {
		it := Item{Setting: s}
		lv, inLocal := lf[s.Key]
		bv, inBase := bf[s.Key]
		var val string
		fv, byFlag := flags[s.Key]
		switch {
		case byFlag:
			it.Source, val, it.Set = "flag", fv, true
		case env[s.Key]:
			it.Source, val, it.Set = "env", os.Getenv(s.Key), true
		case inLocal:
			it.Source, val, it.Set = ".env.local", lv, true
		case inBase:
			it.Source, val, it.Set = ".env", bv, true
		default:
			it.Source, val = "default", s.Default
		}
		it.InFile = inLocal
		it.Overridden = (env[s.Key] || byFlag) && inLocal
		if s.Kind == Secret {
			it.Set = it.Set && val != ""
		} else {
			it.Value, it.FileValue = val, lv
		}
		out = append(out, it)
	}
	return out, nil
}

// Validate checks one value against its setting. An empty value is valid for every setting that has a default
// or can be turned off; use Apply with nil to remove a key instead.
func Validate(s Setting, v string) error {
	if v == "" {
		return nil
	}
	switch s.Kind {
	case Int:
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("%s: %q is not a whole number", s.Key, v)
		}
		if (s.Min != 0 || s.Max != 0) && (n < s.Min || n > s.Max) {
			return fmt.Errorf("%s: %d is outside %d..%d", s.Key, n, s.Min, s.Max)
		}
	case Bool:
		if _, err := strconv.ParseBool(v); err != nil {
			return fmt.Errorf("%s: %q is not true or false", s.Key, v)
		}
	case Enum:
		for _, o := range s.Options {
			if o == v {
				return nil
			}
		}
		return fmt.Errorf("%s: %q is not one of %s", s.Key, v, strings.Join(s.Options, ", "))
	case Duration:
		if _, err := time.ParseDuration(v); err != nil {
			return fmt.Errorf("%s: %q is not a duration such as 30s or 10m", s.Key, v)
		}
	case Address:
		if _, _, err := net.SplitHostPort(v); err != nil {
			return fmt.Errorf("%s: %q is not host:port or :port", s.Key, v)
		}
	case Secret:
		if s.Min > 0 && len(v) < s.Min {
			return fmt.Errorf("%s: at least %d characters", s.Key, s.Min)
		}
	case Peers:
		seen := map[string]bool{}
		parts := strings.Split(v, ",")
		for _, p := range parts {
			id, addr, ok := strings.Cut(strings.TrimSpace(p), "=")
			if !ok || id == "" {
				return fmt.Errorf("%s: %q must be id=host:port", s.Key, p)
			}
			if _, _, err := net.SplitHostPort(addr); err != nil {
				return fmt.Errorf("%s: %q has a bad address", s.Key, p)
			}
			if seen[id] {
				return fmt.Errorf("%s: duplicate node id %q", s.Key, id)
			}
			seen[id] = true
		}
	}
	if strings.ContainsAny(v, "\n\r\x00") {
		return fmt.Errorf("%s: must be a single line", s.Key)
	}
	return nil
}

// Apply writes updates into the file at path (created 0600 when missing), keeping every other line and comment.
// A nil value removes the key. All updates are validated first; either all are written or none. Unknown keys are
// refused: this is not a general environment editor. It also rejects combinations that cannot start.
func Apply(path string, updates map[string]*string) (changed []string, err error) {
	byKey := map[string]Setting{}
	for _, s := range Settings {
		byKey[s.Key] = s
	}
	norm := make(map[string]*string, len(updates))
	for k, v := range updates {
		s, ok := byKey[k]
		if !ok {
			return nil, fmt.Errorf("%s is not a setting", k)
		}
		if v != nil {
			if err := Validate(s, *v); err != nil {
				return nil, err
			}
			// An empty value means "use the default" for everything except the listeners, where empty means
			// "off": drop the key instead of writing KEY="" that would shadow the default with nothing.
			if *v == "" && !s.EmptyOff {
				v = nil
			}
		}
		norm[k] = v
	}
	updates = norm
	cur, err := readEnvFile(path)
	if err != nil {
		return nil, err
	}
	next := map[string]string{}
	for k, v := range cur {
		next[k] = v
	}
	for k, v := range updates {
		if v == nil {
			delete(next, k)
		} else {
			next[k] = *v
		}
	}
	if err := checkCombination(next); err != nil {
		return nil, err
	}
	lines, err := readLines(path)
	if err != nil {
		return nil, err
	}
	written := map[string]bool{}
	var out []string
	for _, ln := range lines {
		k, ok := keyOf(ln)
		if !ok {
			out = append(out, ln)
			continue
		}
		u, touched := updates[k]
		switch {
		case !touched:
			out = append(out, ln)
		case u == nil:
			changed = append(changed, k) // dropped
		default:
			if !written[k] {
				out = append(out, k+"="+quote(*u))
				written[k] = true
				if cur[k] != *u {
					changed = append(changed, k)
				}
			}
		}
	}
	keys := make([]string, 0)
	for k, u := range updates {
		if u != nil && !written[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+quote(*updates[k]))
		changed = append(changed, k)
	}
	if len(changed) == 0 {
		return nil, nil
	}
	return changed, writeAtomic(path, strings.Join(out, "\n")+"\n")
}

// checkCombination rejects file contents that would stop the broker from starting.
func checkCombination(m map[string]string) error {
	if m["KQM_STANDBY"] == "true" || m["KQM_STANDBY"] == "1" {
		if m["KQM_CLUSTER_ID"] != "" {
			return errors.New("standby and a cluster node id are different failover modes: set only one")
		}
	}
	join := m["KQM_CLUSTER_JOIN"] == "true"
	if id := m["KQM_CLUSTER_ID"]; id != "" {
		peers := m["KQM_PEERS"]
		if peers == "" {
			return errors.New("KQM_CLUSTER_ID needs KQM_PEERS")
		}
		found := false
		for _, p := range strings.Split(peers, ",") {
			if k, _, _ := strings.Cut(strings.TrimSpace(p), "="); k == id {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("KQM_CLUSTER_ID %q is not in KQM_PEERS", id)
		}
		if n := len(strings.Split(peers, ",")); !join && n < 3 {
			return fmt.Errorf("a cluster needs at least 3 nodes in KQM_PEERS, got %d (a node joining a running cluster sets KQM_CLUSTER_JOIN=true and lists only itself)", n)
		}
	}
	if m["KQM_PEERS"] != "" && m["KQM_CLUSTER_ID"] == "" {
		return errors.New("KQM_PEERS needs KQM_CLUSTER_ID")
	}
	return nil
}

func quote(v string) string {
	if v == "" || strings.ContainsAny(v, " #\"'\\$`") {
		return strconv.Quote(v)
	}
	return v
}

func keyOf(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", false
	}
	t = strings.TrimPrefix(t, "export ")
	k, _, ok := strings.Cut(t, "=")
	return strings.TrimSpace(k), ok
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out, sc.Err()
}

func readEnvFile(path string) (map[string]string, error) {
	lines, err := readLines(path)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, ln := range lines {
		k, ok := keyOf(ln)
		if !ok {
			continue
		}
		_, v, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(ln), "export "), "=")
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			if uq, err := strconv.Unquote(v); err == nil {
				v = uq
			} else {
				v = v[1 : len(v)-1]
			}
		} else if i := strings.Index(v, " #"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		m[k] = v
	}
	return m, nil
}

func writeAtomic(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
