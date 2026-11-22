package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPIURLOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://cotask.example.com":      "https://cotask.example.com/api",
		"https://cotask.example.com/":     "https://cotask.example.com/api",
		"https://cotask.example.com/api/": "https://cotask.example.com/api",
		"http://localhost:8080/api":       "http://localhost:8080/api",
	} {
		got, err := apiURLOf(in)
		if err != nil || got != want {
			t.Errorf("apiURLOf(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "cotask.example.com", "ftp://x"} {
		if _, err := apiURLOf(in); err == nil {
			t.Errorf("apiURLOf(%q): want an error", in)
		}
	}
}

func TestConnectSavesTheTokenOfTheMachine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("COTASK_HOME", t.TempDir())
	t.Setenv("COTASK_DEVICE_NAME", "build box")
	t.Setenv("COTASK_API", "")
	t.Setenv("COTASK_TOKEN", "")

	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/daemon/connect" || r.Header.Get("Authorization") != "" {
			t.Errorf("request: %s, authorization %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["code"] != "ctc_good" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"the connect command is not valid"}`))
			return
		}
		_, _ = w.Write([]byte(`{"token":"ctm_machine","user":{"name":"Gump"}}`))
	}))
	defer srv.Close()

	run := func(args ...string) (string, error) {
		root := NewRootCmd("test")
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), err
	}

	if _, err := run("connect", srv.URL, "--token", "ctc_bad", "--no-start"); err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("a bad code: %v", err)
	}
	if cfg, _ := LoadConfig(); cfg.Token != "" {
		t.Fatalf("a bad code saved a token")
	}

	out, err := run("connect", srv.URL, "--token", "ctc_good", "--no-start")
	if err != nil || !strings.Contains(out, "Connected to "+srv.URL+"/api as Gump") {
		t.Fatalf("connect: %q, %v", out, err)
	}
	if got["daemonId"] == "" || got["deviceName"] != "build box" {
		t.Fatalf("the request of connect: %v", got)
	}
	cfg, err := LoadConfig()
	if err != nil || cfg.Token != "ctm_machine" || cfg.APIURL != srv.URL+"/api" {
		t.Fatalf("config after connect: %+v, %v", cfg, err)
	}
}
