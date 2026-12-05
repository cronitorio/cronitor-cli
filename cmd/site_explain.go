package cmd

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/cronitorio/cronitor-cli/lib"
	"github.com/kballard/go-shellquote"
	"github.com/spf13/cobra"
)

var (
	siteExplainSite          string
	siteExplainMetric        string
	siteExplainTime          string
	siteExplainStart         string
	siteExplainEnd           string
	siteExplainBaselineStart string
	siteExplainBaselineEnd   string
	siteExplainGroupBy       string
	siteExplainBucket        string
	siteExplainTimezone      string
	siteExplainEnvironment   string
	siteExplainFilters       string
)

var siteExplainCmd = &cobra.Command{
	Use:   "explain <site>",
	Short: "Explain a traffic spike on a RUM site",
	Long: `Explain a spike in a count metric by comparing the spike window against
the preceding period (or an explicit baseline window) across dimensions.

Metrics: session_count (default), event_count, pageview_count.

Time ranges: 1h, 24h, today, 3d, 7d, 14d, 30d, 180d, 4w, mtd, 3m, 6m, 12m, 24m, ytd, custom
  custom requires --start and --end (ISO 8601).
  --baseline-start and --baseline-end override the baseline window and must be passed together.

Pagination and output:
  --page-size sets the maximum number of contributors per dimension (API default 5).
  --page is not supported for explain and returns an error if specified.
  Output defaults to JSON (same as site query); pass --format table for a summary table.

Examples:
  cronitor site explain my-site
  cronitor site explain my-site --metric pageview_count --time 7d
  cronitor site explain --site my-site --group-by browser --page-size 10
  cronitor site explain my-site --time custom --start 2025-12-03T00:00:00Z --end 2025-12-03T23:59:59Z --baseline-start 2025-11-26T00:00:00Z --baseline-end 2025-11-26T23:59:59Z
  cronitor site explain my-site --filter "country_code:eq:US" --format table`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		site, err := resolveSiteExplainTarget(args, siteExplainSite)
		if err != nil {
			Error(err.Error())
			os.Exit(1)
		}

		pageFlag := cmd.Flag("page")
		payload, err := buildSiteExplainPayload(siteExplainInput{
			Site:          site,
			Metric:        siteExplainMetric,
			Time:          siteExplainTime,
			Start:         siteExplainStart,
			End:           siteExplainEnd,
			BaselineStart: siteExplainBaselineStart,
			BaselineEnd:   siteExplainBaselineEnd,
			GroupBy:       siteExplainGroupBy,
			Bucket:        siteExplainBucket,
			Timezone:      siteExplainTimezone,
			Environment:   siteExplainEnvironment,
			Filters:       siteExplainFilters,
			PageSet:       pageFlag != nil && pageFlag.Changed,
			PageSize:      sitePageSize,
		})
		if err != nil {
			Error(err.Error())
			os.Exit(1)
		}

		body, err := json.Marshal(payload)
		if err != nil {
			Error(fmt.Sprintf("Failed to encode explain query: %s", err))
			os.Exit(1)
		}

		client := lib.NewAPIClient(dev, log)
		resp, err := client.POST("/sites/query", body, nil)
		if err != nil {
			Error(fmt.Sprintf("Failed to explain site: %s", err))
			os.Exit(1)
		}

		if !resp.IsSuccess() {
			Error(fmt.Sprintf("API Error (%d): %s", resp.StatusCode, resp.ParseError()))
			os.Exit(1)
		}

		if siteFormat == "table" {
			renderExplainTable(site, resp.Body)
		} else {
			siteOutputToTarget(FormatJSON(resp.Body))
		}
	},
}

func init() {
	siteExplainCmd.Flags().StringVar(&siteExplainSite, "site", "", "Site key (alternative to positional <site>)")
	siteExplainCmd.Flags().StringVar(&siteExplainMetric, "metric", "session_count", "Count metric: session_count, event_count, pageview_count")
	siteExplainCmd.Flags().StringVar(&siteExplainTime, "time", "24h", "Time range: 1h, 24h, today, 3d, 7d, 14d, 30d, 180d, 4w, mtd, 3m, 6m, 12m, 24m, ytd, custom")
	siteExplainCmd.Flags().StringVar(&siteExplainStart, "start", "", "Custom range start (ISO 8601, with --time custom)")
	siteExplainCmd.Flags().StringVar(&siteExplainEnd, "end", "", "Custom range end (ISO 8601, with --time custom)")
	siteExplainCmd.Flags().StringVar(&siteExplainBaselineStart, "baseline-start", "", "Explicit baseline window start (ISO 8601, requires --baseline-end)")
	siteExplainCmd.Flags().StringVar(&siteExplainBaselineEnd, "baseline-end", "", "Explicit baseline window end (ISO 8601, requires --baseline-start)")
	siteExplainCmd.Flags().StringVar(&siteExplainGroupBy, "group-by", "", "Restrict analysis to a single dimension")
	siteExplainCmd.Flags().StringVar(&siteExplainBucket, "bucket", "", "Time bucket: minute, hour, day, week, month")
	siteExplainCmd.Flags().StringVar(&siteExplainTimezone, "timezone", "", "IANA timezone (server default UTC)")
	siteExplainCmd.Flags().StringVar(&siteExplainEnvironment, "environment", "", "Environment key")
	siteExplainCmd.Flags().StringVar(&siteExplainFilters, "filter", "", "Filters: dimension:operator:value (comma-separated)")
}

type siteExplainInput struct {
	Site          string
	Metric        string
	Time          string
	Start         string
	End           string
	BaselineStart string
	BaselineEnd   string
	GroupBy       string
	Bucket        string
	Timezone      string
	Environment   string
	Filters       string
	PageSet       bool
	PageSize      int
}

func resolveSiteExplainTarget(args []string, siteFlag string) (string, error) {
	argSite := ""
	if len(args) > 0 {
		argSite = strings.TrimSpace(args[0])
	}
	flagSite := strings.TrimSpace(siteFlag)
	switch {
	case argSite != "" && flagSite != "" && argSite != flagSite:
		return "", fmt.Errorf("site argument %q and --site %q disagree; pass only one", argSite, flagSite)
	case argSite != "":
		return argSite, nil
	case flagSite != "":
		return flagSite, nil
	default:
		return "", fmt.Errorf("site key is required (pass as argument or --site)")
	}
}

func buildSiteExplainPayload(in siteExplainInput) (map[string]interface{}, error) {
	site := strings.TrimSpace(in.Site)
	if site == "" {
		return nil, fmt.Errorf("site key is required (pass as argument or --site)")
	}
	if in.PageSet {
		return nil, fmt.Errorf("--page is not supported for site explain; use --page-size to limit contributors per dimension")
	}

	metrics := splitAndTrimSite(in.Metric)
	if len(metrics) > 1 {
		return nil, fmt.Errorf("--metric accepts a single metric, got %s", strings.Join(metrics, ", "))
	}
	metric := "session_count"
	if len(metrics) == 1 {
		metric = metrics[0]
	}

	groupBy, err := singleSiteGroupBy(in.GroupBy)
	if err != nil {
		return nil, err
	}

	timeRange := strings.TrimSpace(in.Time)
	start := strings.TrimSpace(in.Start)
	end := strings.TrimSpace(in.End)
	if timeRange == "custom" && (start == "" || end == "") {
		return nil, fmt.Errorf("--start and --end are required when --time is custom")
	}

	baselineStart := strings.TrimSpace(in.BaselineStart)
	baselineEnd := strings.TrimSpace(in.BaselineEnd)
	if (baselineStart == "") != (baselineEnd == "") {
		return nil, fmt.Errorf("--baseline-start and --baseline-end must be provided together")
	}

	payload := map[string]interface{}{
		"site":      site,
		"kind":      "explain",
		"aggregate": []string{metric},
	}
	if timeRange != "" {
		payload["time"] = timeRange
	}
	if start != "" {
		payload["start"] = start
	}
	if end != "" {
		payload["end"] = end
	}
	if baselineStart != "" {
		payload["baseline_start"] = baselineStart
		payload["baseline_end"] = baselineEnd
	}
	if groupBy != "" {
		payload["group_by"] = groupBy
	}
	if v := strings.TrimSpace(in.Bucket); v != "" {
		payload["time_bucket"] = v
	}
	if v := strings.TrimSpace(in.Timezone); v != "" {
		payload["timezone"] = v
	}
	if v := strings.TrimSpace(in.Environment); v != "" {
		payload["environment"] = v
	}
	if strings.TrimSpace(in.Filters) != "" {
		filters, err := parseFilters(in.Filters)
		if err != nil {
			return nil, err
		}
		if len(filters) > 0 {
			payload["filters"] = filters
		}
	}
	if in.PageSize > 0 {
		payload["page_size"] = in.PageSize
	}

	return payload, nil
}

type siteExplainExcludeRule struct {
	Dimension string `json:"dimension"`
	Operator  string `json:"operator"`
	Value     string `json:"value"`
}

type siteExplainResponse struct {
	Data struct {
		Metric string `json:"metric"`
		Spike  struct {
			Start string  `json:"start"`
			End   string  `json:"end"`
			Value float64 `json:"value"`
		} `json:"spike"`
		Baseline struct {
			Start string   `json:"start"`
			End   string   `json:"end"`
			Value float64  `json:"value"`
			Scale *float64 `json:"scale"`
		} `json:"baseline"`
		Change     float64  `json:"change"`
		ChangeRate *float64 `json:"change_rate"`
		Dimensions []struct {
			Dimension     string  `json:"dimension"`
			GrossIncrease float64 `json:"gross_increase"`
			Concentration float64 `json:"concentration"`
			Contributors  []struct {
				Value           string  `json:"value"`
				SpikeValue      float64 `json:"spike_value"`
				BaselineValue   float64 `json:"baseline_value"`
				Change          float64 `json:"change"`
				ShareOfIncrease float64 `json:"share_of_increase"`
			} `json:"contributors"`
		} `json:"dimensions"`
		SuggestedFilters []struct {
			Dimension   string          `json:"dimension"`
			Operator    string          `json:"operator"`
			Value       string          `json:"value"`
			ExcludeRule json.RawMessage `json:"exclude_rule"`
		} `json:"suggested_filters"`
	} `json:"data"`
}

func renderExplainTable(site string, body []byte) {
	var resp siteExplainResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		siteOutputToTarget(FormatJSON(body))
		return
	}

	d := resp.Data
	var sb strings.Builder

	baselinePart := fmt.Sprintf("baseline: %s", formatSiteValue(d.Baseline.Value))
	if d.Baseline.Scale != nil && math.Abs(*d.Baseline.Scale-1.0) > 1e-9 {
		baselinePart += fmt.Sprintf(" (scale: %s)", formatSiteValue(*d.Baseline.Scale))
	}

	ratePart := "n/a"
	if d.ChangeRate != nil {
		ratePart = formatSignedPercent(*d.ChangeRate)
	}

	header := fmt.Sprintf(
		"%s  spike: %s  %s  change: %s (%s)",
		boldStyle.Render(d.Metric),
		formatSiteValue(d.Spike.Value),
		baselinePart,
		formatSignedSiteValue(d.Change),
		ratePart,
	)
	sb.WriteString(header)
	sb.WriteString("\n")

	for _, dim := range d.Dimensions {
		sb.WriteString("\n")
		sb.WriteString(fmt.Sprintf(
			"%s %s\n",
			boldStyle.Render(dim.Dimension),
			mutedStyle.Render(fmt.Sprintf("(gross_increase: %s, concentration: %s)", formatSiteValue(dim.GrossIncrease), formatSiteValue(dim.Concentration))),
		))
		if len(dim.Contributors) == 0 {
			sb.WriteString(mutedStyle.Render("No contributors"))
			sb.WriteString("\n")
			continue
		}
		table := &UITable{
			Headers: []string{"VALUE", "SPIKE", "BASELINE", "CHANGE", "SHARE"},
		}
		for _, c := range dim.Contributors {
			val := c.Value
			if val == "" {
				val = "(empty)"
			}
			table.Rows = append(table.Rows, []string{
				val,
				formatSiteValue(c.SpikeValue),
				formatSiteValue(c.BaselineValue),
				formatSignedSiteValue(c.Change),
				fmt.Sprintf("%.1f%%", c.ShareOfIncrease*100),
			})
		}
		sb.WriteString(table.Render())
	}

	sb.WriteString("\n")
	if len(d.SuggestedFilters) == 0 {
		sb.WriteString(mutedStyle.Render("Suggested filters: none"))
	} else {
		sb.WriteString(boldStyle.Render("Suggested filters:"))
		sb.WriteString("\n")
		for _, f := range d.SuggestedFilters {
			sb.WriteString(fmt.Sprintf("  %s %s:%s:%s\n", mutedStyle.Render(iconDot), f.Dimension, f.Operator, f.Value))
			rawRule := strings.TrimSpace(string(f.ExcludeRule))
			if rawRule == "" {
				continue
			}
			if rawRule == "null" {
				sb.WriteString(fmt.Sprintf("    %s\n", mutedStyle.Render("(cannot be saved as an exclude rule)")))
				continue
			}
			var rule siteExplainExcludeRule
			if err := json.Unmarshal(f.ExcludeRule, &rule); err == nil {
				if cmd := formatSiteExplainExcludeCommand(site, rule); cmd != "" {
					sb.WriteString(fmt.Sprintf("    %s\n", cmd))
				}
			}
		}
	}

	siteOutputToTarget(strings.TrimRight(sb.String(), "\n"))
}

func formatSiteExplainExcludeCommand(site string, rule siteExplainExcludeRule) string {
	if site == "" || rule.Dimension == "" || rule.Value == "" {
		return ""
	}
	args := []string{
		"cronitor", "site", "exclude", "add", site,
		"--dimension", rule.Dimension,
	}
	if rule.Operator != "" {
		args = append(args, "--operator", rule.Operator)
	}
	args = append(args, "--value", rule.Value)
	return shellquote.Join(args...)
}

func formatSignedSiteValue(v float64) string {
	s := formatSiteValue(v)
	if v > 0 {
		return "+" + s
	}
	return s
}

func formatSignedPercent(rate float64) string {
	pct := rate * 100
	formatted := strconv.FormatFloat(pct, 'f', 1, 64)
	if pct > 0 {
		return "+" + formatted + "%"
	}
	return formatted + "%"
}
