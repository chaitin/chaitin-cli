package stats

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/chaitin/chaitin-cli/products/safeline/cmd"
)

func TestNormalizeDimensionsDefaults(t *testing.T) {
	got, err := normalizeDimensions(nil)
	if err != nil {
		t.Fatalf("normalizeDimensions(nil): %v", err)
	}
	want := []string{"src_ip", "host"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default dimensions = %v, want %v", got, want)
	}
}

func TestNormalizeDimensionsDedupeAndTrim(t *testing.T) {
	got, err := normalizeDimensions([]string{" Host ", "attack_type", "host", ""})
	if err != nil {
		t.Fatalf("normalizeDimensions: %v", err)
	}
	want := []string{"host", "attack_type"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dimensions = %v, want %v", got, want)
	}
}

func TestNormalizeDimensionsInvalid(t *testing.T) {
	if _, err := normalizeDimensions([]string{"website"}); err == nil {
		t.Fatal("expected error for unsupported dimension")
	}
}

func TestBuildOverviewQueryDefaults(t *testing.T) {
	dims, err := normalizeDimensions(nil)
	if err != nil {
		t.Fatalf("normalizeDimensions: %v", err)
	}
	query, err := buildOverviewQuery("h", dims, "")
	if err != nil {
		t.Fatalf("buildOverviewQuery: %v", err)
	}
	want := map[string]string{
		"duration": "h",
		"total":    "true",
		"host":     "attack",
		"src_ip":   "attack",
	}
	if !reflect.DeepEqual(query, want) {
		t.Fatalf("query = %v, want %v", query, want)
	}
	if _, ok := query["request_number"]; ok {
		t.Fatal("request_number should be omitted without --timeline")
	}
}

func TestBuildOverviewQueryAllDimensionsAndTimeline(t *testing.T) {
	dims, err := normalizeDimensions([]string{"host", "src_ip", "attack_type", "risk_level"})
	if err != nil {
		t.Fatalf("normalizeDimensions: %v", err)
	}
	query, err := buildOverviewQuery("D", dims, "Deny")
	if err != nil {
		t.Fatalf("buildOverviewQuery: %v", err)
	}
	want := map[string]string{
		"duration":       "d",
		"total":          "true",
		"host":           "attack",
		"src_ip":         "attack",
		"attack_type":    "attack",
		"risk_level":     "attack",
		"request_number": "deny",
	}
	if !reflect.DeepEqual(query, want) {
		t.Fatalf("query = %v, want %v", query, want)
	}
}

func TestBuildOverviewQueryInvalidDuration(t *testing.T) {
	if _, err := buildOverviewQuery("w", []string{"host"}, ""); err == nil {
		t.Fatal("expected error for invalid duration")
	}
}

func TestBuildOverviewQueryInvalidTimeline(t *testing.T) {
	if _, err := buildOverviewQuery("h", []string{"host"}, "requests"); err == nil {
		t.Fatal("expected error for invalid timeline")
	}
}

func TestBuildOverviewOutputOnlyRequestedSections(t *testing.T) {
	result := OverviewResult{
		Host:          [][]interface{}{{"http://test:8080", float64(3)}},
		SrcIP:         [][]interface{}{{"1.2.3.4", float64(2)}},
		AttackType:    [][]interface{}{{float64(1), float64(5)}},
		RiskLevel:     [][]interface{}{{float64(3), float64(5)}},
		RequestNumber: [][]interface{}{{float64(1796090400), float64(10)}},
		Total:         map[string]int{"request": 10, "attack": 5, "deny": 5},
	}

	out := buildOverviewOutput(result, []string{"attack_type"}, "request")
	for _, absent := range []string{"host", "src_ip", "risk_level"} {
		if _, ok := out[absent]; ok {
			t.Fatalf("%s should not be present when not requested", absent)
		}
	}
	for _, present := range []string{"attack_type", "request_number", "total"} {
		if _, ok := out[present]; !ok {
			t.Fatalf("%s should be present", present)
		}
	}
}

func TestParseOverviewResult(t *testing.T) {
	payload := map[string]interface{}{
		"host":           [][]interface{}{{"http://test:8080", 93}},
		"src_ip":         [][]interface{}{{"1.2.3.4", 93}},
		"attack_type":    [][]interface{}{{0, 64}},
		"risk_level":     [][]interface{}{{3, 86}},
		"request_number": [][]interface{}{{1796090400, 205}},
		"total":          map[string]int{"request": 205, "attack": 93, "deny": 93},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	res, err := parseOverviewResult(raw)
	if err != nil {
		t.Fatalf("parseOverviewResult: %v", err)
	}
	if len(res.Host) != 1 || res.Host[0][0] != "http://test:8080" {
		t.Fatalf("host = %v", res.Host)
	}
	if len(res.AttackType) != 1 || res.AttackType[0][0].(float64) != 0 {
		t.Fatalf("attack_type = %v", res.AttackType)
	}
	if len(res.RequestNumber) != 1 || res.RequestNumber[0][0].(float64) != 1796090400 {
		t.Fatalf("request_number = %v", res.RequestNumber)
	}
	if res.Total["attack"] != 93 {
		t.Fatalf("total = %v", res.Total)
	}
}

func TestOverviewCommandFlags(t *testing.T) {
	c := newOverviewCmd()
	for _, name := range []string{"duration", "dimension", "timeline"} {
		if c.Flags().Lookup(name) == nil {
			t.Fatalf("missing --%s flag", name)
		}
	}
}

func TestToInt(t *testing.T) {
	cases := []interface{}{float64(3), 3, int64(3), json.Number("3"), "3"}
	for _, input := range cases {
		got, ok := toInt(input)
		if !ok || got != 3 {
			t.Fatalf("toInt(%#v) = (%d, %v), want (3, true)", input, got, ok)
		}
	}
	if _, ok := toInt("not-a-number"); ok {
		t.Fatal("toInt should reject non-numeric strings")
	}
}

func withClientGlobals(t *testing.T, baseURL string) func() {
	t.Helper()

	oldURL, oldKey, oldOutput, oldInsecure := cmd.URL, cmd.APIKey, cmd.Output, cmd.Insecure
	cmd.URL, cmd.APIKey, cmd.Output, cmd.Insecure = baseURL, "test-key", "", false
	return func() {
		cmd.URL, cmd.APIKey, cmd.Output, cmd.Insecure = oldURL, oldKey, oldOutput, oldInsecure
	}
}

func newTestOverviewServer(t *testing.T, payload string) (*httptest.Server, func() url.Values) {
	t.Helper()

	var mu sync.Mutex
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.URL.Query()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	return srv, func() url.Values {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	runErr := fn()
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	out := <-done
	if runErr != nil {
		t.Fatalf("execute command: %v", runErr)
	}
	return out
}

func TestOverviewCommandDefaultOrderAndTimeline(t *testing.T) {
	payload := `{"err":null,"data":{` +
		`"host":[["http://test",5]],` +
		`"src_ip":[["1.2.3.4",5]],` +
		`"attack_type":[[null,7]],` +
		`"risk_level":[[3,5]],` +
		`"request_number":[[1796090400,9]],` +
		`"total":{"request":5,"attack":5,"deny":5}}}`
	srv, query := newTestOverviewServer(t, payload)
	defer srv.Close()
	defer withClientGlobals(t, srv.URL)()

	c := newOverviewCmd()
	c.SetArgs([]string{"--timeline", "Deny"})
	out := captureStdout(t, func() error { return c.Execute() })

	q := query()
	if got := q.Get("request_number"); got != "deny" {
		t.Fatalf("request_number = %q, want deny", got)
	}
	for _, dim := range []string{"src_ip", "host"} {
		if got := q.Get(dim); got != "attack" {
			t.Fatalf("%s = %q, want attack", dim, got)
		}
	}

	srcIdx := strings.Index(out, "Top Source IPs:")
	hostIdx := strings.Index(out, "Top Hosts:")
	if srcIdx < 0 || hostIdx < 0 || srcIdx > hostIdx {
		t.Fatalf("default table order should be src_ip before host, got:\n%s", out)
	}
	if !strings.Contains(out, "Hourly Denies:") {
		t.Fatalf("timeline title missing, got:\n%s", out)
	}
}

func TestOverviewCommandUnknownAttackType(t *testing.T) {
	payload := `{"err":null,"data":{` +
		`"attack_type":[[0,3],[null,7],["oops",2]],` +
		`"total":{"request":12,"attack":12,"deny":12}}}`
	srv, query := newTestOverviewServer(t, payload)
	defer srv.Close()
	defer withClientGlobals(t, srv.URL)()

	c := newOverviewCmd()
	c.SetArgs([]string{"--dimension", "attack_type"})
	out := captureStdout(t, func() error { return c.Execute() })

	if got := query().Get("attack_type"); got != "attack" {
		t.Fatalf("attack_type = %q, want attack", got)
	}
	if !strings.Contains(out, "SQL Injection") {
		t.Fatalf("numeric code 0 should map to SQL Injection, got:\n%s", out)
	}
	if strings.Count(out, "Unknown") != 2 {
		t.Fatalf("null and non-numeric codes should map to Unknown, got:\n%s", out)
	}
	if strings.Contains(out, "oops") || strings.Contains(out, "<nil>") {
		t.Fatalf("invalid code leaked into table, got:\n%s", out)
	}
}
