package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	funnelMinSteps     = 2
	funnelMaxSteps     = 10
	funnelMinWindowSec = 60
	funnelMaxWindowSec = 86400
	funnelMaxEventLen  = 64
	funnelMaxPathLen   = 1024
	funnelMaxLabelLen  = 128
)

type funnelStepFilter struct {
	Dimension string `json:"dimension"`
	Operator  string `json:"operator"`
	Value     string `json:"value"`
}

type funnelStep struct {
	EventName string             `json:"event_name"`
	Filters   []funnelStepFilter `json:"filters,omitempty"`
	Label     string             `json:"label,omitempty"`
}

func applyFunnelQueryPayload(in siteQueryInput, payload map[string]interface{}) error {
	if in.MetricsSet || strings.TrimSpace(in.Metrics) != "" {
		return fmt.Errorf("--metric/--aggregate cannot be used with --type funnel")
	}
	if strings.TrimSpace(in.GroupBy) != "" {
		return fmt.Errorf("--group-by cannot be used with --type funnel")
	}
	if in.SearchSet || strings.TrimSpace(in.Search) != "" {
		return fmt.Errorf("--search cannot be used with --type funnel")
	}
	if strings.TrimSpace(in.OrderBy) != "" {
		return fmt.Errorf("--order-by cannot be used with --type funnel")
	}

	steps, err := buildFunnelSteps(in.Steps)
	if err != nil {
		return err
	}
	payload["steps"] = steps

	if in.WindowSet || strings.TrimSpace(in.Window) != "" {
		windowSeconds, err := parseFunnelWindow(in.Window)
		if err != nil {
			return err
		}
		payload["window_seconds"] = windowSeconds
	}
	return nil
}

func buildFunnelSteps(rawSteps []string) ([]funnelStep, error) {
	if len(rawSteps) < funnelMinSteps {
		return nil, fmt.Errorf("funnel needs at least %d --step flags, got %d", funnelMinSteps, len(rawSteps))
	}
	if len(rawSteps) > funnelMaxSteps {
		return nil, fmt.Errorf("funnel allows at most %d --step flags, got %d", funnelMaxSteps, len(rawSteps))
	}

	steps := make([]funnelStep, 0, len(rawSteps))
	for i, raw := range rawSteps {
		step, err := parseFunnelStep(i+1, raw)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	return steps, nil
}

func parseFunnelStep(stepNum int, raw string) (funnelStep, error) {
	spec, label, hasLabel := strings.Cut(raw, " as ")
	spec = strings.TrimSpace(spec)
	if hasLabel {
		label = strings.TrimSpace(label)
		if label == "" {
			return funnelStep{}, fmt.Errorf("step %d (%q): label after \" as \" cannot be empty", stepNum, raw)
		}
		if utf8.RuneCountInString(label) > funnelMaxLabelLen {
			return funnelStep{}, fmt.Errorf("step %d (%q): label exceeds %d characters", stepNum, raw, funnelMaxLabelLen)
		}
	}

	if strings.EqualFold(spec, "pageview") {
		return funnelStep{EventName: "Pageview", Label: label}, nil
	}

	if len(spec) >= len("pageview:") && strings.EqualFold(spec[:len("pageview:")], "pageview:") {
		pathSpec := spec[len("pageview:"):]
		filter, err := parseFunnelPathFilter(stepNum, raw, pathSpec)
		if err != nil {
			return funnelStep{}, err
		}
		return funnelStep{
			EventName: "Pageview",
			Filters:   []funnelStepFilter{filter},
			Label:     label,
		}, nil
	}

	if len(spec) >= len("event:") && strings.EqualFold(spec[:len("event:")], "event:") {
		eventName := spec[len("event:"):]
		if eventName == "" {
			return funnelStep{}, fmt.Errorf("step %d (%q): event name cannot be empty", stepNum, raw)
		}
		if utf8.RuneCountInString(eventName) > funnelMaxEventLen {
			return funnelStep{}, fmt.Errorf("step %d (%q): event name must be 1..%d characters", stepNum, raw, funnelMaxEventLen)
		}
		return funnelStep{
			EventName: eventName,
			Label:     label,
		}, nil
	}

	return funnelStep{}, fmt.Errorf("step %d (%q): invalid step; expected pageview, pageview:<path> (optional trailing * or *contains*), or event:<name>", stepNum, raw)
}

func parseFunnelPathFilter(stepNum int, raw, pathSpec string) (funnelStepFilter, error) {
	if pathSpec == "" {
		return funnelStepFilter{}, fmt.Errorf("step %d (%q): path after pageview: cannot be empty", stepNum, raw)
	}

	hasLeading := strings.HasPrefix(pathSpec, "*")
	hasTrailing := strings.HasSuffix(pathSpec, "*")

	var op, value string
	switch {
	case hasLeading && hasTrailing:
		if len(pathSpec) <= 2 {
			return funnelStepFilter{}, fmt.Errorf("step %d (%q): path value cannot be empty after stripping *", stepNum, raw)
		}
		op = "contains"
		value = pathSpec[1 : len(pathSpec)-1]
	case hasLeading:
		return funnelStepFilter{}, fmt.Errorf("step %d (%q): leading * without trailing * is not supported; use *value* for contains", stepNum, raw)
	case hasTrailing:
		op = "startsWith"
		value = pathSpec[:len(pathSpec)-1]
	default:
		op = "eq"
		value = pathSpec
	}

	if value == "" {
		return funnelStepFilter{}, fmt.Errorf("step %d (%q): path value cannot be empty", stepNum, raw)
	}
	if utf8.RuneCountInString(value) > funnelMaxPathLen {
		return funnelStepFilter{}, fmt.Errorf("step %d (%q): path value exceeds %d characters", stepNum, raw, funnelMaxPathLen)
	}

	return funnelStepFilter{
		Dimension: "path",
		Operator:  op,
		Value:     value,
	}, nil
}

func parseFunnelWindow(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("invalid --window %q: must be between %d and %d seconds (1m to 24h)", raw, funnelMinWindowSec, funnelMaxWindowSec)
	}

	if secs, err := strconv.Atoi(s); err == nil {
		if secs < funnelMinWindowSec || secs > funnelMaxWindowSec {
			return 0, fmt.Errorf("invalid --window %q: must be between %d and %d seconds (1m to 24h)", raw, funnelMinWindowSec, funnelMaxWindowSec)
		}
		return secs, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid --window %q: expected a duration (e.g. 30m, 1h, 24h) or integer seconds (%d..%d)", raw, funnelMinWindowSec, funnelMaxWindowSec)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid --window %q: must be between %d and %d seconds (1m to 24h)", raw, funnelMinWindowSec, funnelMaxWindowSec)
	}
	if d%time.Second != 0 {
		return 0, fmt.Errorf("invalid --window %q: must be whole seconds (%d..%d)", raw, funnelMinWindowSec, funnelMaxWindowSec)
	}
	if d < funnelMinWindowSec*time.Second || d > funnelMaxWindowSec*time.Second {
		return 0, fmt.Errorf("invalid --window %q: must be between %d and %d seconds (1m to 24h)", raw, funnelMinWindowSec, funnelMaxWindowSec)
	}
	return int(d / time.Second), nil
}

func resolveSiteQueryFormat(kind, format string, jsonFlag bool) (string, error) {
	format = strings.TrimSpace(format)
	if jsonFlag {
		if format != "" && format != "json" {
			return "", fmt.Errorf("cannot combine --json with --format %s", format)
		}
		return "json", nil
	}
	if format != "" {
		return format, nil
	}
	if kind == "funnel" {
		return "table", nil
	}
	return "json", nil
}

func renderFunnelTable(result map[string]interface{}) {
	data, ok := result["data"].([]interface{})
	if !ok || len(data) == 0 {
		fmt.Println("No data")
		return
	}

	table := &UITable{
		Headers: []string{"STEP", "LABEL", "SESSIONS", "FROM PREV", "FROM START", "DROP-OFF"},
	}

	for i, item := range data {
		row, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		stepNum := i + 1
		if n, ok := row["step"].(float64); ok {
			stepNum = int(n)
		}
		fromPrev := "-"
		dropoff := "-"
		if stepNum != 1 {
			fromPrev = formatFunnelPercent(row["conversion_from_previous"])
			dropoff = formatFunnelDropoff(row["dropoff_from_previous"], row["dropoff_rate_from_previous"])
		}
		table.Rows = append(table.Rows, []string{
			strconv.Itoa(stepNum),
			formatFunnelLabel(row),
			formatSiteValue(row["sessions"]),
			fromPrev,
			formatFunnelPercent(row["conversion_from_start"]),
			dropoff,
		})
	}

	if len(table.Rows) == 0 {
		fmt.Println("No data")
		return
	}
	siteOutputToTarget(table.Render())
}

func formatFunnelLabel(row map[string]interface{}) string {
	if label, ok := row["label"].(string); ok && strings.TrimSpace(label) != "" {
		return strings.TrimSpace(label)
	}
	eventName, _ := row["event_name"].(string)
	var filterParts []string
	if filters, ok := row["filters"].([]interface{}); ok {
		for _, item := range filters {
			f, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			dim, _ := f["dimension"].(string)
			op, _ := f["operator"].(string)
			val := formatSiteValue(f["value"])
			filterParts = append(filterParts, fmt.Sprintf("%s %s %s", dim, op, val))
		}
	}
	if len(filterParts) > 0 {
		return fmt.Sprintf("%s (%s)", eventName, strings.Join(filterParts, ", "))
	}
	if eventName != "" {
		return eventName
	}
	return "-"
}

func formatFunnelPercent(v interface{}) string {
	f, ok := v.(float64)
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", f*100)
}

func formatFunnelDropoff(countVal, rateVal interface{}) string {
	count := formatSiteValue(countVal)
	rate := formatFunnelPercent(rateVal)
	if count == "-" && rate == "-" {
		return "-"
	}
	if rate == "-" {
		return count
	}
	return fmt.Sprintf("%s (%s)", count, rate)
}
