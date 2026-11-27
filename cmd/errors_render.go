package cmd

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/cronitorio/cronitor-cli/lib"
)

// Rendering for cronitor errors get and cronitor errors events.

// sentryPayload is the part of a scrubbed Sentry event that the CLI
// prints. exception, breadcrumbs and tags each come either as a list or
// wrapped in {"values": [...]}; tags can also be an object.
type sentryPayload struct {
	Exception   json.RawMessage `json:"exception"`
	Breadcrumbs json.RawMessage `json:"breadcrumbs"`
	Tags        json.RawMessage `json:"tags"`
}

type sentryException struct {
	Type       string `json:"type"`
	Value      string `json:"value"`
	Module     string `json:"module"`
	Stacktrace *struct {
		Frames []sentryFrame `json:"frames"`
	} `json:"stacktrace"`
}

type sentryFrame struct {
	Filename    string `json:"filename"`
	AbsPath     string `json:"abs_path"`
	Module      string `json:"module"`
	Function    string `json:"function"`
	Lineno      int    `json:"lineno"`
	ContextLine string `json:"context_line"`
	InApp       *bool  `json:"in_app"`
}

// sentryValues decodes a Sentry interface that is either a list or a
// {"values": [...]} object.
func sentryValues[T any](raw json.RawMessage) []T {
	if len(raw) == 0 {
		return nil
	}
	var list []T
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var wrapped struct {
		Values []T `json:"values"`
	}
	if json.Unmarshal(raw, &wrapped) == nil {
		return wrapped.Values
	}
	return nil
}

const fieldLabelWidth = 15

type field struct {
	label string
	value string
}

// writeFields writes "  Label:        value" lines. Empty values are left out
// unless keepEmpty, which prints "-".
func writeFields(sb *strings.Builder, fields []field, keepEmpty bool) {
	for _, f := range fields {
		value := f.value
		if value == "" {
			if !keepEmpty {
				continue
			}
			value = "-"
		}
		sb.WriteString("  " + mutedStyle.Render(fmt.Sprintf("%-*s", fieldLabelWidth, f.label+":")) + value + "\n")
	}
}

func stampWithAgo(stamp string, now time.Time) string {
	if stamp == "" {
		return ""
	}
	return fmt.Sprintf("%s (%s)", displayStamp(stamp), relativeTime(stamp, now))
}

func appWithKey(app lib.ResourceRef) string {
	if app.Name != "" && app.Key != "" {
		return fmt.Sprintf("%s (%s)", app.Name, app.Key)
	}
	return appDisplayName(app)
}

func envRefDisplay(ref *lib.ResourceRef) string {
	if ref == nil {
		return ""
	}
	if ref.Key != "" {
		return ref.Key
	}
	return ref.Name
}

func formatGroupEnvironments(envs []lib.ErrorGroupEnvironment) string {
	if len(envs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(envs))
	for _, e := range envs {
		noun := "events"
		if e.EventCount == 1 {
			noun = "event"
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %d %s)", e.Key, e.Status, e.EventCount, noun))
	}
	return strings.Join(parts, ", ")
}

func renderErrorGroupDetail(d lib.ErrorGroupDetail, now time.Time) string {
	var sb strings.Builder
	sb.WriteString(boldStyle.Render(d.Title) + "\n")

	fields := []field{
		{"Key", d.Key},
		{"App", appWithKey(d.App)},
		{"Culprit", d.Culprit},
		{"Type", d.Type},
		{"Level", styleLevel(d.Level, d.Level)},
		{"Events", fmt.Sprintf("%d", d.EventCount)},
		{"First seen", stampWithAgo(d.FirstSeen, now)},
		{"Last seen", stampWithAgo(d.LastSeen, now)},
		{"Environments", formatGroupEnvironments(d.Environments)},
	}
	if d.FirstRelease != "" {
		fields = append(fields, field{"First release", d.FirstRelease})
	}
	if d.LastRelease != "" {
		fields = append(fields, field{"Last release", d.LastRelease})
	}
	if len(d.Sparkline) > 0 {
		fields = append(fields, field{"Last 24h", renderSparkline(d.Sparkline)})
	}
	writeFields(&sb, fields, true)

	if d.LatestEvent != nil {
		sb.WriteString("\n" + boldStyle.Render("Latest event") + "\n")
		sb.WriteString(renderErrorEvent(*d.LatestEvent, now))
	}
	return sb.String()
}

func renderErrorEventDetail(ev lib.ErrorEvent, now time.Time) string {
	title := ev.Title
	if title == "" && ev.Exception != nil {
		title = strings.TrimSpace(ev.Exception.Type + ": " + ev.Exception.Value)
	}
	if title == "" {
		title = ev.Message
	}
	return boldStyle.Render(title) + "\n" + renderErrorEvent(ev, now)
}

// renderErrorEvent prints an event's fields, its stack trace (or message for
// capture_message events), breadcrumb count, tags, and extra data.
func renderErrorEvent(ev lib.ErrorEvent, now time.Time) string {
	var sb strings.Builder

	handled := ""
	if ev.Handled != nil {
		handled = map[bool]string{true: "yes", false: "no"}[*ev.Handled]
	}
	user := ""
	if ev.User != nil {
		var parts []string
		for _, p := range []string{ev.User.ID, ev.User.Email, ev.User.IPAddress} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		user = strings.Join(parts, " ")
	}
	sdk := ""
	if ev.SDK != nil {
		sdk = strings.TrimSpace(ev.SDK.Name + " " + ev.SDK.Version)
	}
	message := ""
	if ev.Message != "" && (ev.Exception == nil || ev.Message != ev.Exception.Value) {
		message = ev.Message
	}
	fingerprintParts := ""
	if len(ev.FingerprintParts) > 0 {
		fingerprintParts = strings.Join(ev.FingerprintParts, ", ")
	}
	writeFields(&sb, []field{
		{"Event", ev.EventID},
		{"Timestamp", stampWithAgo(ev.Timestamp, now)},
		{"Level", styleLevel(ev.Level, ev.Level)},
		{"App", appWithKey(ev.App)},
		{"Environment", envRefDisplay(ev.Environment)},
		{"Message", message},
		{"Release", ev.Release},
		{"Dist", ev.Dist},
		{"Server", ev.ServerName},
		{"Transaction", ev.Transaction},
		{"Logger", ev.Logger},
		{"Handled", handled},
		{"Mechanism", ev.Mechanism},
		{"Fingerprint", fingerprintParts},
		{"User", user},
		{"SDK", sdk},
	}, false)

	var payload sentryPayload
	hasPayload := len(ev.Payload) > 0 && json.Unmarshal(ev.Payload, &payload) == nil

	exceptions := sentryValues[sentryException](payload.Exception)
	if len(exceptions) > 0 || ev.Exception != nil {
		sb.WriteString("\n")
		sb.WriteString(renderTraceback(ev, exceptions))
	} else if ev.Message == "" && ev.Title != "" {
		sb.WriteString("\n" + ev.Title + "\n")
	}

	if hasPayload {
		sb.WriteString(fmt.Sprintf("\nBreadcrumbs: %d\n", len(sentryValues[json.RawMessage](payload.Breadcrumbs))))
	}
	tags := eventTags(ev.Tags, payload.Tags)
	if len(tags) == 0 {
		if hasPayload || ev.Tags != nil {
			sb.WriteString("Tags: none\n")
		}
	} else {
		sb.WriteString("Tags: " + strings.Join(tags, ", ") + "\n")
	}
	if extra := sortedPairs(ev.Extra); len(extra) > 0 {
		sb.WriteString("Extra: " + strings.Join(extra, ", ") + "\n")
	}
	return sb.String()
}

// renderTraceback prints each exception like a Python traceback, frames
// oldest first. Chained exceptions print in the order Sentry stores them,
// the one that was raised last at the end.
func renderTraceback(ev lib.ErrorEvent, exceptions []sentryException) string {
	if len(exceptions) == 0 && ev.Exception != nil {
		exceptions = []sentryException{{
			Type:   ev.Exception.Type,
			Value:  ev.Exception.Value,
			Module: ev.Exception.Module,
		}}
	}

	var sb strings.Builder
	anyFrames := false
	for i, exc := range exceptions {
		if i > 0 {
			sb.WriteString("\n" + mutedStyle.Render("The above exception was followed by:") + "\n\n")
		}
		if exc.Stacktrace != nil && len(exc.Stacktrace.Frames) > 0 {
			anyFrames = true
			sb.WriteString("Traceback (most recent call last):\n")
			for _, fr := range exc.Stacktrace.Frames {
				sb.WriteString(renderFrame(fr))
			}
		}
		sb.WriteString(exceptionLine(exc) + "\n")
	}
	if !anyFrames {
		sb.WriteString(mutedStyle.Render("No stack trace") + "\n")
	}
	return sb.String()
}

func exceptionLine(exc sentryException) string {
	name := exc.Type
	if exc.Module != "" && exc.Module != "builtins" && exc.Module != "__builtin__" && exc.Module != "exceptions" {
		name = exc.Module + "." + name
	}
	if name == "" {
		name = "Error"
	}
	if exc.Value == "" {
		return errorStyle.Render(name)
	}
	return errorStyle.Render(name+":") + " " + exc.Value
}

func renderFrame(fr sentryFrame) string {
	file := fr.Filename
	if file == "" {
		file = fr.AbsPath
	}
	if file == "" {
		file = fr.Module
	}
	if file == "" {
		file = "<unknown>"
	}
	location := fmt.Sprintf("File %q", file)
	if fr.Lineno > 0 {
		location += fmt.Sprintf(", line %d", fr.Lineno)
	}
	function := fr.Function
	if function == "" {
		function = "?"
	}
	location += ", in " + function

	library := fr.InApp != nil && !*fr.InApp
	var sb strings.Builder
	if library {
		sb.WriteString("  " + mutedStyle.Render("[lib] "+location) + "\n")
	} else {
		sb.WriteString("  " + location + "\n")
	}
	if line := strings.TrimSpace(fr.ContextLine); line != "" {
		if library {
			line = mutedStyle.Render(line)
		}
		sb.WriteString("    " + line + "\n")
	}
	return sb.String()
}

// eventTags returns "key=value" pairs sorted by key: the event's tags, or
// the payload's when the event has none.
func eventTags(tags map[string]interface{}, payloadTags json.RawMessage) []string {
	values := map[string]string{}
	for k, v := range tags {
		values[k] = tagValue(v)
	}
	if len(values) == 0 && len(payloadTags) > 0 {
		var obj map[string]interface{}
		var pairs [][]interface{}
		if json.Unmarshal(payloadTags, &obj) == nil {
			for k, v := range obj {
				values[k] = tagValue(v)
			}
		} else if json.Unmarshal(payloadTags, &pairs) == nil {
			for _, p := range pairs {
				if len(p) == 2 {
					values[tagValue(p[0])] = tagValue(p[1])
				}
			}
		}
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+values[k])
	}
	return out
}

func sortedPairs(m map[string]interface{}) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+tagValue(m[k]))
	}
	return out
}

func tagValue(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

// renderSparkline draws one block per hour, oldest first. Hours with no
// events use the lowest block; any event lifts an hour above it.
func renderSparkline(points []lib.SparklinePoint) string {
	var peak, total int64
	for _, p := range points {
		total += p.Count
		if p.Count > peak {
			peak = p.Count
		}
	}
	var sb strings.Builder
	top := len(sparkBlocks) - 1
	for _, p := range points {
		idx := 0
		if p.Count > 0 && peak > 0 {
			idx = int(math.Ceil(float64(p.Count) * float64(top) / float64(peak)))
			if idx < 1 {
				idx = 1
			}
			if idx > top {
				idx = top
			}
		}
		sb.WriteRune(sparkBlocks[idx])
	}
	noun := "events"
	if total == 1 {
		noun = "event"
	}
	return fmt.Sprintf("%s  %d %s, peak %d/h", sb.String(), total, noun, peak)
}

func renderErrorEventTable(page lib.ErrorEventPage) string {
	if len(page.Data) == 0 {
		return mutedStyle.Render("No events found")
	}
	table := &UITable{
		Headers: []string{"TIMESTAMP", "LEVEL", "EVENT ID", "ENVIRONMENT", "RELEASE", "TITLE"},
	}
	for _, ev := range page.Data {
		table.Rows = append(table.Rows, []string{
			displayStamp(ev.Timestamp),
			styleLevel(ev.Level, ev.Level),
			ev.EventID,
			dashIfEmpty(envRefDisplay(ev.Environment)),
			dashIfEmpty(ev.Release),
			truncateRunes(ev.Title, 40),
		})
	}
	output := table.Render()
	if page.HasMore && page.NextCursor != "" {
		output += "\n" + mutedStyle.Render(fmt.Sprintf("next_cursor: %s  (pass it to --cursor for older events)", page.NextCursor))
	}
	return output
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
