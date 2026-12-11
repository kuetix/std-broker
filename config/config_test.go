package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sp(s string) *string { return &s }

func TestApplyKeepsOtherLinesAndIsAtomic(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env.local")
	os.WriteFile(p, []byte("# mine\nFOO=bar\nKQM_PORT=9000\n\nexport KAHADB_SYNC=always\n"), 0o600)
	ch, err := Apply(p, map[string]*string{"KQM_PORT": sp("9100"), "KAHADB_SYNC": nil, "KQM_STOMP": sp("")})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	got := string(b)
	for _, want := range []string{"# mine\n", "FOO=bar\n", "KQM_PORT=9100\n", "KQM_STOMP=\"\"\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "KAHADB_SYNC") || strings.Contains(got, "9000") {
		t.Fatalf("old values survived:\n%s", got)
	}
	if strings.Contains(got, "KQM_STOMP=\"\"") == false {
		t.Fatalf("an empty listener address (disabled) must be kept:\n%s", got)
	}
	if len(ch) != 3 {
		t.Fatalf("changed = %v", ch)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestApplyRefusesBadInputWithoutWriting(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env.local")
	cases := map[string]map[string]*string{
		"unknown key":      {"PATH": sp("/x")},
		"not a number":     {"KQM_PORT": sp("eight")},
		"out of range":     {"KQM_PORT": sp("70000")},
		"bad enum":         {"KAHADB_SYNC": sp("sometimes")},
		"short secret":     {"JWT_SECRET": sp("short")},
		"bad address":      {"KQM_MQTT": sp("1883")},
		"two peers":        {"KQM_CLUSTER_ID": sp("n1"), "KQM_PEERS": sp("n1=a:1,n2=b:1")},
		"id not in peers":  {"KQM_CLUSTER_ID": sp("x"), "KQM_PEERS": sp("n1=a:1,n2=b:1,n3=c:1")},
		"peers w/o id":     {"KQM_PEERS": sp("n1=a:1,n2=b:1,n3=c:1")},
		"standby+cluster":  {"KQM_STANDBY": sp("true"), "KQM_CLUSTER_ID": sp("n1"), "KQM_PEERS": sp("n1=a:1,n2=b:1,n3=c:1")},
		"newline smuggled": {"AI_MODEL": sp("x\nJWT_SECRET=evil")},
		"duplicate id":     {"KQM_CLUSTER_ID": sp("n1"), "KQM_PEERS": sp("n1=a:1,n1=b:1,n3=c:1")},
	}
	for name, u := range cases {
		if _, err := Apply(p, u); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s: wrote a file despite the error", name)
		}
	}
	join := map[string]*string{"KQM_CLUSTER_ID": sp("n4"), "KQM_PEERS": sp("n4=h:7000"), "KQM_CLUSTER_JOIN": sp("true")}
	if _, err := Apply(filepath.Join(t.TempDir(), ".env.local"), join); err != nil {
		t.Fatalf("a joining node lists only itself: %v", err)
	}
	ok := map[string]*string{"KQM_CLUSTER_ID": sp("n1"), "KQM_PEERS": sp("n1=a:1,n2=b:1,n3=c:1")}
	if _, err := Apply(p, ok); err != nil {
		t.Fatalf("valid cluster config refused: %v", err)
	}
}

func TestDescribeSourcesAndSecrets(t *testing.T) {
	dir := t.TempDir()
	local, base := filepath.Join(dir, ".env.local"), filepath.Join(dir, ".env")
	os.WriteFile(local, []byte("KQM_PORT=9100\nJWT_SECRET=supersecretvalue-123\nKAHADB_SYNC=always\n"), 0o600)
	os.WriteFile(base, []byte("KAHADB_SYNC=never\nAPP_ENV=development\n"), 0o600)
	t.Setenv("KAHADB_SYNC", "interval") // real environment wins
	CaptureEnv()
	items, err := Describe(local, base)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]Item{}
	for _, it := range items {
		by[it.Key] = it
	}
	if it := by["KQM_PORT"]; it.Source != ".env.local" || it.Value != "9100" {
		t.Fatalf("port: %+v", it)
	}
	if it := by["KAHADB_SYNC"]; it.Source != "env" || it.Value != "interval" || !it.Overridden || it.FileValue != "always" {
		t.Fatalf("sync: %+v", it)
	}
	if it := by["APP_ENV"]; it.Source != ".env" {
		t.Fatalf("app env: %+v", it)
	}
	if it := by["KQM_STOMP"]; it.Source != "default" || it.Value != ":61613" {
		t.Fatalf("stomp: %+v", it)
	}
	j := by["JWT_SECRET"]
	if !j.Set || j.Value != "" || j.FileValue != "" {
		t.Fatalf("a secret leaked or is not reported as set: %+v", j)
	}
}

func TestFlagBeatsEverything(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, ".env.local")
	os.WriteFile(local, []byte("KQM_PORT=9100\n"), 0o600)
	CaptureEnv()
	SetFlag("KQM_PORT", "18602")
	defer func() { rtMu.Lock(); delete(runtimeFlags, "KQM_PORT"); rtMu.Unlock() }()
	items, _ := Describe(local, filepath.Join(dir, ".env"))
	for _, it := range items {
		if it.Key == "KQM_PORT" {
			if it.Source != "flag" || it.Value != "18602" || !it.Overridden {
				t.Fatalf("%+v", it)
			}
			return
		}
	}
	t.Fatal("KQM_PORT missing")
}

func TestEmptyMeansDefaultExceptListeners(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env.local")
	os.WriteFile(p, []byte("KAHADB_MAX_FILE_MB=32\n"), 0o600)
	if _, err := Apply(p, map[string]*string{"KAHADB_MAX_FILE_MB": sp(""), "AI_MODEL": sp("")}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "KAHADB_MAX_FILE_MB") || strings.Contains(string(b), "AI_MODEL") {
		t.Fatalf("empty values must remove the keys, got:\n%s", b)
	}
}
