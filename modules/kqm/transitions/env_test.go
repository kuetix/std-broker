package transitions

import (
	"strings"
	"testing"
)

func secret(t *testing.T, env map[string]string, name, def string) (map[string]interface{}, error) {
	t.Helper()
	for _, k := range []string{"APP_ENV", "KQM_ALLOW_DEV_PASSWORDS", "KQM_T_PASSWORD"} {
		t.Setenv(k, "")
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	r := (&envTransitions{}).Secret(name, def)
	if r.Error != nil {
		return nil, r.Error
	}
	return r.Response.(map[string]interface{}), nil
}

func TestSecretFromEnvWins(t *testing.T) {
	got, err := secret(t, map[string]string{"KQM_T_PASSWORD": "a-real-secret", "APP_ENV": "development"}, "KQM_T_PASSWORD", "dev")
	if err != nil || got["value"] != "a-real-secret" || got["source"] != "env" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestSecretMissingIsRefusedOutsideDevelopment(t *testing.T) {
	for _, env := range []map[string]string{{}, {"APP_ENV": "production"}, {"KQM_ALLOW_DEV_PASSWORDS": "0"}} {
		if _, err := secret(t, env, "KQM_T_PASSWORD", "dev-default"); err == nil || !strings.Contains(err.Error(), "KQM_T_PASSWORD") {
			t.Fatalf("%v: must be refused, got %v", env, err)
		}
	}
}

func TestSecretDevDefaultOnlyInDevelopment(t *testing.T) {
	for _, env := range []map[string]string{{"APP_ENV": "development"}, {"KQM_ALLOW_DEV_PASSWORDS": "1"}} {
		got, err := secret(t, env, "KQM_T_PASSWORD", "dev-default")
		if err != nil || got["value"] != "dev-default" || got["source"] != "dev-default" {
			t.Fatalf("%v: %v %v", env, got, err)
		}
	}
	if _, err := secret(t, map[string]string{"APP_ENV": "development"}, "KQM_T_PASSWORD", ""); err == nil {
		t.Fatal("no default means no fallback, even in development")
	}
}

func TestSecretTooShortIsRefused(t *testing.T) {
	if _, err := secret(t, map[string]string{"KQM_T_PASSWORD": "short"}, "KQM_T_PASSWORD", "dev"); err == nil {
		t.Fatal("a short env password must be refused")
	}
}
