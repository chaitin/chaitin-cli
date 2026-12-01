package stats

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/chaitin/chaitin-cli/products/safeline/cmd"
	"github.com/spf13/cobra"
)

const overviewPath = "/api/OverviewAPI"

// defaultOverviewDimensions keeps the historical table order: source IPs first, then hosts.
var defaultOverviewDimensions = []string{"src_ip", "host"}

var overviewDimensions = map[string]bool{
	"host":        true,
	"src_ip":      true,
	"attack_type": true,
	"risk_level":  true,
}

var timelineMetrics = map[string]string{
	"request": "Hourly Requests",
	"attack":  "Hourly Attacks",
	"deny":    "Hourly Denies",
}

var attackTypeNames = map[int]string{
	0:  "SQL Injection",
	1:  "XSS",
	2:  "CSRF",
	3:  "SSRF",
	4:  "DoS",
	5:  "Backdoor",
	6:  "Deserialization",
	7:  "Code Execution",
	8:  "Code Injection",
	9:  "Command Injection",
	10: "File Upload",
	11: "File Inclusion",
	12: "Redirection",
	13: "Weak Permission",
	14: "Info Leak",
	15: "Unauthorized Access",
	16: "Unsafe Config",
	17: "XML Entity Injection",
	18: "XPath Injection",
	19: "LDAP Injection",
	20: "Directory Traversal",
	21: "Scanner",
	22: "Permission Bypass",
	23: "ACL Bypass",
	24: "File Write",
	25: "File Download",
	26: "File Deletion",
	27: "Logic Error",
	28: "CRLF Injection",
	29: "SSTI",
	30: "Click Hijacking",
	31: "Buffer Overflow",
	32: "Integer Overflow",
	33: "Format String",
	34: "Race Condition",
	35: "Max",
	61: "Timeout",
	62: "Unknown",
}

var riskLevelNames = map[int]string{
	1: "Low",
	2: "Medium",
	3: "High",
}

// NewCommand creates the stats command.
func NewCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "stats",
		Short: "Statistics and overview commands",
		Long:  "Commands for viewing SafeLine statistics and overview data.",
	}
	c.AddCommand(newOverviewCmd())
	return c
}

// OverviewResult represents the filtered overview response.
type OverviewResult struct {
	SrcIP         [][]interface{} `json:"src_ip"`
	Host          [][]interface{} `json:"host"`
	AttackType    [][]interface{} `json:"attack_type"`
	RiskLevel     [][]interface{} `json:"risk_level"`
	RequestNumber [][]interface{} `json:"request_number"`
	Total         map[string]int  `json:"total"`
}

func (r OverviewResult) dimensionValues(dimension string) [][]interface{} {
	switch dimension {
	case "host":
		return r.Host
	case "src_ip":
		return r.SrcIP
	case "attack_type":
		return r.AttackType
	case "risk_level":
		return r.RiskLevel
	}
	return nil
}

func newOverviewCmd() *cobra.Command {
	var (
		duration   string
		dimensions []string
		timeline   string
	)

	c := &cobra.Command{
		Use:   "overview",
		Short: "Get statistics overview",
		Long: `Get statistics overview for the specified duration.

Duration options:
  h    24 hours (hourly breakdown)
  d    30 days (daily breakdown)

Dimensions (--dimension, repeatable or comma-separated):
  host         Top hosts with attack counts
  src_ip       Top source IPs with attack counts
  attack_type  Attack type distribution
  risk_level   Risk level distribution
  Default: src_ip,host

Timeline (--timeline):
  request|attack|deny    Hourly series for the selected metric

Response fields:
  total        Total request, deny, and attack counts

Examples:
  # Get 24-hour statistics
  safeline stats overview --duration h

  # Get 30-day statistics
  safeline stats overview --duration d

  # Attack type and risk level distribution
  safeline stats overview --duration h --dimension attack_type,risk_level

  # Hourly request timeline
  safeline stats overview --duration h --timeline request

  # Everything in one call
  safeline stats overview --duration d --dimension host,src_ip,attack_type,risk_level --timeline deny`,
		RunE: func(c *cobra.Command, args []string) error {
			dims, err := normalizeDimensions(dimensions)
			if err != nil {
				return err
			}

			// Normalize once so the query and the rendered section title agree.
			timeline = strings.ToLower(strings.TrimSpace(timeline))
			query, err := buildOverviewQuery(duration, dims, timeline)
			if err != nil {
				return err
			}

			cl := cmd.NewClient()
			env, err := cl.Do("GET", overviewPath, nil, query)
			if err != nil {
				return err
			}

			result, err := parseOverviewResult(env.Data)
			if err != nil {
				return err
			}

			if cmd.GetOutput() == "json" {
				return cmd.PrintResult(c, buildOverviewOutput(result, dims, timeline))
			}
			return printOverviewTable(result, dims, timeline)
		},
	}

	c.Flags().StringVar(&duration, "duration", "h", "Statistics duration (h=24h, d=30d)")
	c.Flags().StringSliceVar(&dimensions, "dimension", nil, "Dimensions to break down (host, src_ip, attack_type, risk_level; comma-separated or repeated; default src_ip,host)")
	c.Flags().StringVar(&timeline, "timeline", "", "Hourly timeline metric (request, attack, deny)")
	c.RegisterFlagCompletionFunc("duration", func(c *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{"h", "d"}, cobra.ShellCompDirectiveNoFileComp
	})
	c.RegisterFlagCompletionFunc("dimension", func(c *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{"host", "src_ip", "attack_type", "risk_level"}, cobra.ShellCompDirectiveNoFileComp
	})
	c.RegisterFlagCompletionFunc("timeline", func(c *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{"request", "attack", "deny"}, cobra.ShellCompDirectiveNoFileComp
	})

	return c
}

func normalizeDimensions(values []string) ([]string, error) {
	if len(values) == 0 {
		return append([]string(nil), defaultOverviewDimensions...), nil
	}

	seen := make(map[string]bool, len(values))
	dims := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if !overviewDimensions[value] {
			return nil, fmt.Errorf("invalid --dimension %q: choose from host, src_ip, attack_type, risk_level", value)
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		dims = append(dims, value)
	}
	if len(dims) == 0 {
		return append([]string(nil), defaultOverviewDimensions...), nil
	}
	return dims, nil
}

func buildOverviewQuery(duration string, dimensions []string, timeline string) (map[string]string, error) {
	duration = strings.ToLower(strings.TrimSpace(duration))
	if duration == "" {
		duration = "h"
	}
	if duration != "h" && duration != "d" {
		return nil, fmt.Errorf("invalid --duration %q: use h or d", duration)
	}

	timeline = strings.ToLower(strings.TrimSpace(timeline))
	if timeline != "" && timelineMetrics[timeline] == "" {
		return nil, fmt.Errorf("invalid --timeline %q: use request, attack, or deny", timeline)
	}

	query := map[string]string{
		"duration": duration,
		"total":    "true",
	}
	for _, dimension := range dimensions {
		query[dimension] = "attack"
	}
	if timeline != "" {
		query["request_number"] = timeline
	}
	return query, nil
}

func parseOverviewResult(data json.RawMessage) (OverviewResult, error) {
	var result OverviewResult
	if err := json.Unmarshal(data, &result); err != nil {
		return OverviewResult{}, err
	}
	return result, nil
}

func buildOverviewOutput(result OverviewResult, dimensions []string, timeline string) map[string]interface{} {
	out := map[string]interface{}{"total": result.Total}
	for _, dimension := range dimensions {
		out[dimension] = result.dimensionValues(dimension)
	}
	if timeline != "" {
		out["request_number"] = result.RequestNumber
	}
	return out
}

func printOverviewTable(result OverviewResult, dimensions []string, timeline string) error {
	cmd.PrintKeyValue(map[string]string{
		"Requests": fmt.Sprintf("%d", result.Total["request"]),
		"Attacks":  fmt.Sprintf("%d", result.Total["attack"]),
		"Deny":     fmt.Sprintf("%d", result.Total["deny"]),
	})

	for _, dimension := range dimensions {
		printDimensionSection(dimension, result.dimensionValues(dimension))
	}
	if timeline != "" {
		printTimelineSection(timeline, result.RequestNumber)
	}

	return nil
}

func printDimensionSection(dimension string, entries [][]interface{}) {
	if len(entries) == 0 {
		return
	}

	switch dimension {
	case "host":
		fmt.Println()
		fmt.Println("Top Hosts:")
		rows := make([][]string, 0, len(entries))
		for i, entry := range entries {
			if len(entry) < 2 {
				continue
			}
			rows = append(rows, []string{fmt.Sprintf("%d", i+1), fmt.Sprintf("%v", entry[0]), fmt.Sprintf("%v", entry[1])})
		}
		cmd.PrintTable([]string{"#", "Host", "Count"}, rows)
	case "src_ip":
		fmt.Println()
		fmt.Println("Top Source IPs:")
		rows := make([][]string, 0, len(entries))
		for i, entry := range entries {
			if len(entry) < 2 {
				continue
			}
			rows = append(rows, []string{fmt.Sprintf("%d", i+1), fmt.Sprintf("%v", entry[0]), fmt.Sprintf("%v", entry[1])})
		}
		cmd.PrintTable([]string{"#", "IP", "Count"}, rows)
	case "attack_type":
		fmt.Println()
		fmt.Println("Attack Types:")
		rows := make([][]string, 0, len(entries))
		for i, entry := range entries {
			if len(entry) < 2 {
				continue
			}
			code, ok := toInt(entry[0])
			name, codeText := "Unknown", "-"
			if ok {
				codeText = fmt.Sprintf("%d", code)
				if known := attackTypeNames[code]; known != "" {
					name = known
				}
			}
			rows = append(rows, []string{fmt.Sprintf("%d", i+1), name, codeText, fmt.Sprintf("%v", entry[1])})
		}
		cmd.PrintTable([]string{"#", "Type", "Code", "Count"}, rows)
	case "risk_level":
		fmt.Println()
		fmt.Println("Risk Levels:")
		rows := make([][]string, 0, len(entries))
		for i, entry := range entries {
			if len(entry) < 2 {
				continue
			}
			code, ok := toInt(entry[0])
			name, codeText := "Unknown", "-"
			if ok {
				codeText = fmt.Sprintf("%d", code)
				if known := riskLevelNames[code]; known != "" {
					name = known
				}
			}
			rows = append(rows, []string{fmt.Sprintf("%d", i+1), name, codeText, fmt.Sprintf("%v", entry[1])})
		}
		cmd.PrintTable([]string{"#", "Level", "Code", "Count"}, rows)
	}
}

func printTimelineSection(metric string, entries [][]interface{}) {
	if len(entries) == 0 {
		return
	}

	fmt.Println()
	fmt.Println(timelineMetrics[metric] + ":")
	rows := make([][]string, 0, len(entries))
	for _, entry := range entries {
		if len(entry) < 2 {
			continue
		}
		epoch, ok := toInt(entry[0])
		if !ok {
			continue
		}
		rows = append(rows, []string{time.Unix(int64(epoch), 0).Format("2006-01-02 15:04"), fmt.Sprintf("%v", entry[1])})
	}
	cmd.PrintTable([]string{"Time", "Count"}, rows)
}

func toInt(value interface{}) (int, bool) {
	switch v := value.(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		return int(n), err == nil
	case string:
		var n int
		_, err := fmt.Sscanf(v, "%d", &n)
		return n, err == nil
	}
	return 0, false
}
