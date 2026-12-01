package stats

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestNormalizeDimensionsDefaults(t *testing.T) {
	got, err := normalizeDimensions(nil)
	if err != nil {
		t.Fatalf("normalizeDimensions(nil): %v", err)
	}
	want := []string{"host", "src_ip"}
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
