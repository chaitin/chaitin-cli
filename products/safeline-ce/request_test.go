package safelinece

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resetRuntime(t *testing.T) {
	t.Helper()
	prevCfg := runtimeCfg
	prevDry := dryRun
	t.Cleanup(func() {
		runtimeCfg = prevCfg
		dryRun = prevDry
	})
	runtimeCfg = runtimeConfig{}
	dryRun = false
}

func TestSiteCreateSendsSchemaBodyDirectly(t *testing.T) {
	resetRuntime(t)
	var got []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/open/site" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":1}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	body := `{"server_names":["example.invalid"],"ports":["443_ssl"],"upstreams":["http://192.0.2.15:3001"]}`
	cmd.SetArgs([]string{"site", "create", "--url", server.URL, "--api-key", "local-probe", "--request", body, "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("body = %s, unmarshal error = %v", got, err)
	}
	if _, ok := parsed["request"]; ok {
		t.Fatalf("body wrapped request field: %s", got)
	}
	names, ok := parsed["server_names"].([]any)
	if !ok || len(names) != 1 || names[0] != "example.invalid" {
		t.Fatalf("server_names = %#v", parsed["server_names"])
	}
}

func TestDryRunDoesNotSendOrLeakToken(t *testing.T) {
	resetRuntime(t)
	dryRun = true
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cmd := NewCommand()
	var stderr strings.Builder
	cmd.SetOut(io.Discard)
	cmd.SetErr(&stderr)
	body := `{"server_names":["example.invalid"],"ports":["443_ssl"],"upstreams":["http://192.0.2.15:3001"]}`
	cmd.SetArgs([]string{"site", "create", "--url", server.URL, "--api-key", "local-probe-secret", "--request", body})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if requests != 0 {
		t.Fatalf("dry-run sent %d requests", requests)
	}
	got := stderr.String()
	if !strings.Contains(got, "POST") || !strings.Contains(got, "/api/open/site") {
		t.Fatalf("dry-run output = %q", got)
	}
	if strings.Contains(got, "local-probe-secret") {
		t.Fatalf("dry-run leaked API key:\n%s", got)
	}
}

func TestInvalidRequestJSONDoesNotSend(t *testing.T) {
	for _, isDryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "send", true: "dry-run"}[isDryRun], func(t *testing.T) {
			resetRuntime(t)
			dryRun = isDryRun
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
			}))
			defer server.Close()

			cmd := NewCommand()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SetArgs([]string{"site", "create", "--url", server.URL, "--api-key", "local-probe", "--request", "{"})
			if err := cmd.Execute(); err == nil {
				t.Fatal("expected invalid JSON error")
			}
			if requests != 0 {
				t.Fatalf("invalid JSON sent %d requests", requests)
			}
		})
	}
}

func TestSSLGetUsesIntegerPathID(t *testing.T) {
	resetRuntime(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/open/cert/7" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":7}}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"ssl", "get", "--url", server.URL, "--api-key", "local-probe", "--id", "7", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestSSLUploadSendsManualCert(t *testing.T) {
	resetRuntime(t)
	dir := t.TempDir()
	crtPath := filepath.Join(dir, "site.crt")
	keyPath := filepath.Join(dir, "site.key")
	if err := os.WriteFile(crtPath, []byte("BEGIN CERT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte("BEGIN PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}

	var got []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/open/cert" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":3}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"ssl", "upload", "--url", server.URL, "--api-key", "local-probe", "--crt", crtPath, "--key", keyPath, "--id", "9"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("body = %s, unmarshal error = %v", got, err)
	}
	if parsed["type"] != float64(2) {
		t.Fatalf("type = %#v, body = %s", parsed["type"], got)
	}
	if parsed["id"] != float64(9) {
		t.Fatalf("id = %#v", parsed["id"])
	}
	manual, ok := parsed["manual"].(map[string]any)
	if !ok || manual["crt"] != "BEGIN CERT" || manual["key"] != "BEGIN PRIVATE KEY" {
		t.Fatalf("manual = %#v", parsed["manual"])
	}
}

func TestSSLUploadDryRunPrintsPathsOnly(t *testing.T) {
	resetRuntime(t)
	dryRun = true
	dir := t.TempDir()
	crtPath := filepath.Join(dir, "site.crt")
	keyPath := filepath.Join(dir, "site.key")
	if err := os.WriteFile(crtPath, []byte("BEGIN CERT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte("BEGIN PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	cmd := NewCommand()
	var stderr strings.Builder
	cmd.SetOut(io.Discard)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"ssl", "upload", "--url", server.URL, "--api-key", "local-probe-secret", "--crt", crtPath, "--key", keyPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if requests != 0 {
		t.Fatalf("dry-run sent %d requests", requests)
	}
	got := stderr.String()
	if !strings.Contains(got, crtPath) || !strings.Contains(got, keyPath) || !strings.Contains(got, "POST") {
		t.Fatalf("dry-run output = %q", got)
	}
	if strings.Contains(got, "BEGIN CERT") || strings.Contains(got, "BEGIN PRIVATE KEY") || strings.Contains(got, "local-probe-secret") {
		t.Fatalf("dry-run leaked secret material:\n%s", got)
	}
}

func TestSiteDeleteSendsBody(t *testing.T) {
	resetRuntime(t)
	var method, path string
	var got []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":null}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"site", "delete", "--url", server.URL, "--api-key", "local-probe", "--request", `{"ids":[2]}`, "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if method != http.MethodDelete || path != "/api/open/site" {
		t.Fatalf("request = %s %s", method, path)
	}
	var parsed map[string]any
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("body = %s, unmarshal error = %v", got, err)
	}
	ids, ok := parsed["ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != float64(2) {
		t.Fatalf("ids = %#v, body = %s", parsed["ids"], got)
	}
}

func TestSSLCreateDoesNotWrapRequestsField(t *testing.T) {
	resetRuntime(t)
	var got []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":1}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	body := `{"type":3,"acme":{"domains":["example.invalid"],"email":"admin@example.invalid"}}`
	cmd.SetArgs([]string{"ssl", "create", "--url", server.URL, "--api-key", "local-probe", "--requests", body, "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("body = %s, unmarshal error = %v", got, err)
	}
	if _, ok := parsed["requests"]; ok {
		t.Fatalf("body wrapped requests field: %s", got)
	}
	if parsed["type"] != float64(3) {
		t.Fatalf("type = %#v, body = %s", parsed["type"], got)
	}
}

func TestAttackLogReplacesColonID(t *testing.T) {
	resetRuntime(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/open/record/evt-1" || strings.Contains(r.URL.Path, ":") {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"event_id":"evt-1"}}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"log", "attack", "get", "--url", server.URL, "--api-key", "local-probe", "--id", "evt-1", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestIPGroupGetSendsIntegerQuery(t *testing.T) {
	resetRuntime(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/open/ipgroup/detail" || r.URL.Query().Get("id") != "1" {
			t.Errorf("request = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"id":1}}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"ipgroup", "get", "--url", server.URL, "--api-key", "local-probe", "--id", "1", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestAuditLogUsesNewPathAndFallsBackOnlyOn404(t *testing.T) {
	resetRuntime(t)
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/open/audit_log") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"msg":"not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"total":0}}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"log", "audit", "list", "--url", server.URL, "--api-key", "local-probe", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(paths) != 2 || !strings.HasSuffix(paths[0], "/open/audit_log") || !strings.HasSuffix(paths[1], "/business/audit_log") {
		t.Fatalf("paths = %#v", paths)
	}
}

func TestAuditLogLicenseRequiredDoesNotFallBack(t *testing.T) {
	resetRuntime(t)
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"msg":"license required"}`))
	}))
	defer server.Close()

	cmd := NewCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"log", "audit", "list", "--url", server.URL, "--api-key", "local-probe", "-o", "json"})
	err := cmd.Execute()
	cliErr, ok := err.(*CLIError)
	if !ok || cliErr.StatusCode != http.StatusForbidden {
		t.Fatalf("error = %#v", err)
	}
	if len(paths) != 1 || !strings.HasSuffix(paths[0], "/open/audit_log") {
		t.Fatalf("paths = %#v", paths)
	}
}
