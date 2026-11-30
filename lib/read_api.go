package lib

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Read API for Error Apps, error groups, and error events: GET /api/error-apps
// and GET /api/errors. The cronitor errors commands and the MCP tools share
// these types and query builders.

// ErrorGroupsPath and ErrorAppsPath are relative to APIBaseURL.
const (
	ErrorGroupsPath = "/errors"
	ErrorAppsPath   = "/error-apps"
)

// ResourceRef identifies a related resource such as an Error App or environment.
type ResourceRef struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ErrorApp is one row of GET /api/error-apps.
type ErrorApp struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	IngestKey string `json:"ingest_key"`
	IngestURL string `json:"ingest_url"`
	Created   string `json:"created"`
	Updated   string `json:"updated"`
}

// ErrorAppPage is the GET /api/error-apps response.
type ErrorAppPage struct {
	Page       int        `json:"page"`
	PageCount  int        `json:"page_count"`
	PageSize   int        `json:"page_size"`
	TotalCount int        `json:"total_count"`
	Data       []ErrorApp `json:"data"`
}

// ErrorGroupEnvironment holds per-environment status and counts for an error group.
type ErrorGroupEnvironment struct {
	Key         string  `json:"key"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	FirstSeen   string  `json:"first_seen"`
	LastSeen    string  `json:"last_seen"`
	EventCount  int64   `json:"event_count"`
	ResolvedAt  *string `json:"resolved_at"`
	IgnoredAt   *string `json:"ignored_at"`
	RegressedAt *string `json:"regressed_at"`
}

// ErrorGroup is one row of GET /api/errors.
type ErrorGroup struct {
	Key          string                  `json:"key"`
	App          ResourceRef             `json:"app"`
	Title        string                  `json:"title"`
	Culprit      string                  `json:"culprit"`
	Type         string                  `json:"type"`
	Level        string                  `json:"level"`
	Fingerprint  string                  `json:"fingerprint"`
	FirstSeen    string                  `json:"first_seen"`
	LastSeen     string                  `json:"last_seen"`
	EventCount   int64                   `json:"event_count"`
	FirstRelease string                  `json:"first_release"`
	LastRelease  string                  `json:"last_release"`
	LastEventID  string                  `json:"last_event_id"`
	Environments []ErrorGroupEnvironment `json:"environments"`
}

// ErrorGroupPage is the GET /api/errors response.
type ErrorGroupPage struct {
	Page       int          `json:"page"`
	PageCount  int          `json:"page_count"`
	PageSize   int          `json:"page_size"`
	TotalCount int          `json:"total_count"`
	Data       []ErrorGroup `json:"data"`
}

// SparklinePoint is one hourly bucket of a group's sparkline.
type SparklinePoint struct {
	Timestamp string `json:"timestamp"`
	Count     int64  `json:"count"`
}

// ErrorGroupDetail is the GET /api/errors/{key} response: the group, 24
// hourly counts (oldest first), and the latest event with its payload.
type ErrorGroupDetail struct {
	ErrorGroup
	Sparkline   []SparklinePoint `json:"sparkline"`
	LatestEvent *ErrorEvent      `json:"latest_event"`
}

// EventException is the exception summary on an error event.
type EventException struct {
	Type   string `json:"type"`
	Value  string `json:"value"`
	Module string `json:"module"`
}

// EventUser is the user an error event was reported for.
type EventUser struct {
	ID        string `json:"id,omitempty"`
	Email     string `json:"email,omitempty"`
	IPAddress string `json:"ip_address,omitempty"`
}

// EventSDK is the SDK that sent an error event.
type EventSDK struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ErrorEvent is one error event. Payload, the scrubbed Sentry event, is
// present on GET /api/errors/{key}/events/{event_id} and on a group's
// latest_event.
type ErrorEvent struct {
	EventID          string                 `json:"event_id"`
	GroupKey         string                 `json:"group_key"`
	App              ResourceRef            `json:"app"`
	Environment      *ResourceRef           `json:"environment"`
	Timestamp        string                 `json:"timestamp"`
	Received         string                 `json:"received"`
	Level            string                 `json:"level"`
	Platform         string                 `json:"platform"`
	Logger           string                 `json:"logger"`
	Transaction      string                 `json:"transaction"`
	ServerName       string                 `json:"server_name"`
	Release          string                 `json:"release"`
	Dist             string                 `json:"dist"`
	Tag              string                 `json:"tag"`
	Title            string                 `json:"title"`
	Message          string                 `json:"message"`
	Culprit          string                 `json:"culprit"`
	Exception        *EventException        `json:"exception"`
	Handled          *bool                  `json:"handled"`
	Mechanism        string                 `json:"mechanism"`
	Fingerprint      string                 `json:"fingerprint"`
	FingerprintParts []string               `json:"fingerprint_parts"`
	Tags             map[string]interface{} `json:"tags"`
	Extra            map[string]interface{} `json:"extra"`
	User             *EventUser             `json:"user"`
	SDK              *EventSDK              `json:"sdk"`
	Payload          json.RawMessage        `json:"payload,omitempty"`
}

// ErrorEventPage is the GET /api/errors/{key}/events response.
type ErrorEventPage struct {
	Data       []ErrorEvent `json:"data"`
	NextCursor string       `json:"next_cursor"`
	HasMore    bool         `json:"has_more"`
}

// ErrorAppQuery holds the pagination parameters of GET /api/error-apps.
type ErrorAppQuery struct {
	Page     int
	PageSize int
}

// Params returns the query string parameters. Empty values are left out.
func (q ErrorAppQuery) Params() map[string]string {
	p := map[string]string{}
	if q.Page > 1 {
		p["page"] = strconv.Itoa(q.Page)
	}
	if q.PageSize > 0 {
		p["pageSize"] = strconv.Itoa(q.PageSize)
	}
	return p
}

// ErrorGroupQuery holds the filters of GET /api/errors.
type ErrorGroupQuery struct {
	App      string // error app key (app_<16 hex>)
	Env      string // environment key or name
	Status   string // open, resolved, ignored
	Level    string // fatal, error, warning, info, debug
	Start    string // unix seconds or ISO 8601
	End      string
	Search   string // matches title, culprit, type, or key
	OrderBy  string
	Page     int
	PageSize int
}

// Params returns the query string parameters. Empty filters are left out.
func (q ErrorGroupQuery) Params() map[string]string {
	p := map[string]string{}
	setParam(p, "app", q.App)
	setParam(p, "env", q.Env)
	setParam(p, "status", strings.ToLower(strings.TrimSpace(q.Status)))
	setParam(p, "level", NormalizeErrorLevel(q.Level))
	setParam(p, "start", q.Start)
	setParam(p, "end", q.End)
	setParam(p, "q", q.Search)
	setParam(p, "orderBy", q.OrderBy)
	if q.Page > 1 {
		p["page"] = strconv.Itoa(q.Page)
	}
	if q.PageSize > 0 {
		p["pageSize"] = strconv.Itoa(q.PageSize)
	}
	return p
}

// ErrorEventQuery holds the filters of GET /api/errors/{key}/events.
type ErrorEventQuery struct {
	Env    string
	App    string
	Cursor string
	Limit  int
}

// Params returns the query string parameters. Empty filters are left out.
func (q ErrorEventQuery) Params() map[string]string {
	p := map[string]string{}
	setParam(p, "env", q.Env)
	setParam(p, "app", q.App)
	setParam(p, "cursor", q.Cursor)
	if q.Limit > 0 {
		p["limit"] = strconv.Itoa(q.Limit)
	}
	return p
}

func setParam(p map[string]string, key, value string) {
	if value = strings.TrimSpace(value); value != "" {
		p[key] = value
	}
}

// NormalizeErrorLevel lower-cases an error level and accepts "warn" for
// "warning", the spelling error events use.
func NormalizeErrorLevel(level string) string {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "warn" {
		return "warning"
	}
	return level
}

// ErrorGroupPath is the path of one error group.
func ErrorGroupPath(key string) string {
	return ErrorGroupsPath + "/" + url.PathEscape(key)
}

// ErrorAppPath is the path of one Error App.
func ErrorAppPath(key string) string {
	return ErrorAppsPath + "/" + url.PathEscape(key)
}

// ErrorEventsPath is the path of a group's event list.
func ErrorEventsPath(key string) string {
	return ErrorGroupPath(key) + "/events"
}

// ErrorEventPath is the path of one event in a group.
func ErrorEventPath(key, eventID string) string {
	return ErrorEventsPath(key) + "/" + url.PathEscape(eventID)
}

var (
	errorGroupKeyPattern = regexp.MustCompile(`^err_[0-9a-f]{16}$`)
	errorAppKeyPattern   = regexp.MustCompile(`^app_[0-9a-f]{16}$`)
	errorEventIDPattern  = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// NormalizeErrorGroupID lower-cases an error group key and checks that it
// matches err_<16 hex>.
func NormalizeErrorGroupID(key string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(key))
	if !errorGroupKeyPattern.MatchString(norm) {
		return "", fmt.Errorf("error group key must match err_<16 hex>, got %q", key)
	}
	return norm, nil
}

// NormalizeErrorAppID lower-cases an Error App key and checks that it
// matches app_<16 hex>.
func NormalizeErrorAppID(key string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(key))
	if !errorAppKeyPattern.MatchString(norm) {
		return "", fmt.Errorf("error app key must match app_<16 hex>, got %q", key)
	}
	return norm, nil
}

// NormalizeErrorEventID lower-cases an event id, drops UUID dashes, and
// checks that 32 hex characters remain.
func NormalizeErrorEventID(id string) (string, error) {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(id), "-", ""))
	if !errorEventIDPattern.MatchString(norm) {
		return "", fmt.Errorf("event id must be 32 hex characters, got %q", id)
	}
	return norm, nil
}

var (
	lookbackFull = regexp.MustCompile(`^(\d+[smhdw])+$`)
	lookbackPart = regexp.MustCompile(`(\d+)([smhdw])`)
	lookbackUnit = map[string]time.Duration{
		"s": time.Second,
		"m": time.Minute,
		"h": time.Hour,
		"d": 24 * time.Hour,
		"w": 7 * 24 * time.Hour,
	}
)

// ParseLookback parses a positive duration such as 30m, 24h, 7d, 2w or
// 1d12h. Units are s, m, h, d (24 hours) and w (7 days).
func ParseLookback(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if !lookbackFull.MatchString(s) {
		return 0, fmt.Errorf("invalid duration %q: use a number and unit such as 30m, 24h, 7d or 2w", s)
	}
	var total time.Duration
	for _, m := range lookbackPart.FindAllStringSubmatch(s, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %v", s, err)
		}
		total += time.Duration(n) * lookbackUnit[m[2]]
	}
	if total <= 0 {
		return 0, fmt.Errorf("invalid duration %q: must be greater than zero", s)
	}
	return total, nil
}

// LookbackStart returns now minus the lookback as unix seconds, the form
// the read API accepts for start=.
func LookbackStart(lookback string, now time.Time) (string, error) {
	d, err := ParseLookback(lookback)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(now.Add(-d).Unix(), 10), nil
}
