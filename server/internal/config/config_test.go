package config

import (
	"strings"
	"testing"
)

const testKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" // 32 bytes

func TestProductionRefusesToStartWithoutTheSecretsKey(t *testing.T) {
	box, err := Config{Env: "production"}.Secrets()
	if err == nil || box != nil || !strings.Contains(err.Error(), "COTASK_SECRETS_KEY") {
		t.Fatalf("production without a key: %v, %v", box, err)
	}
	if box, err := (Config{Env: "production", SecretsKey: testKey}).Secrets(); err != nil || box == nil {
		t.Fatalf("production with a key: %v, %v", box, err)
	}
}

func TestDevelopmentRunsWithoutTheSecretsKey(t *testing.T) {
	if box, err := (Config{}).Secrets(); err != nil || box != nil {
		t.Fatalf("development without a key: %v, %v", box, err)
	}
}

func TestABadSecretsKeyIsAlwaysAnError(t *testing.T) {
	for _, env := range []string{"", "production"} {
		if _, err := (Config{Env: env, SecretsKey: "short"}).Secrets(); err == nil {
			t.Errorf("env %q accepts a bad key", env)
		}
	}
}
