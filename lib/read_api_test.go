package lib_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cronitorio/cronitor-cli/lib"
)

func TestErrorsQueryParams(t *testing.T) {
	q := lib.ErrorGroupQuery{
		App:      "app_0123456789abcdef",
		Env:      "production",
		Status:   "OPEN",
		Level:    "WARN",
		Start:    "1761700000",
		End:      "2026-10-29T00:00:00Z",
		Search:   "decode error",
		OrderBy:  "-event_count",
		Page:     2,
		PageSize: 100,
	}
	want := map[string]string{
		"app":      "app_0123456789abcdef",
		"env":      "production",
		"status":   "open",
		"level":    "warning",
		"start":    "1761700000",
		"end":      "2026-10-29T00:00:00Z",
		"q":        "decode error",
		"orderBy":  "-event_count",
		"page":     "2",
		"pageSize": "100",
	}
	assertParams(t, q.Params(), want)

	assertParams(t, lib.ErrorGroupQuery{Page: 1}.Params(), map[string]string{})
}

func TestErrorsEventQueryParams(t *testing.T) {
	q := lib.ErrorEventQuery{
		Env:    "staging",
		App:    "app_0123456789abcdef",
		Cursor: "1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026",
		Limit:  25,
	}
	assertParams(t, q.Params(), map[string]string{
		"env":    "staging",
		"app":    "app_0123456789abcdef",
		"cursor": "1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026",
		"limit":  "25",
	})
}

func TestErrorAppQueryParams(t *testing.T) {
	assertParams(t, lib.ErrorAppQuery{Page: 2, PageSize: 25}.Params(), map[string]string{
		"page":     "2",
		"pageSize": "25",
	})
	assertParams(t, lib.ErrorAppQuery{Page: 1}.Params(), map[string]string{})
}

func TestErrorsPaths(t *testing.T) {
	g := "err_a95936e78b4b51bf"
	if got := lib.ErrorGroupPath(g); got != "/errors/"+g {
		t.Errorf("ErrorGroupPath = %q", got)
	}
	if got := lib.ErrorEventsPath(g); got != "/errors/"+g+"/events" {
		t.Errorf("ErrorEventsPath = %q", got)
	}
	e := strings.Repeat("cd", 16)
	if got := lib.ErrorEventPath(g, e); got != "/errors/"+g+"/events/"+e {
		t.Errorf("ErrorEventPath = %q", got)
	}
	a := "app_0123456789abcdef"
	if got := lib.ErrorAppPath(a); got != "/error-apps/"+a {
		t.Errorf("ErrorAppPath = %q", got)
	}
}

func TestErrorsNormalizeGroupID(t *testing.T) {
	full := "ERR_A95936E78B4B51BF"
	got, err := lib.NormalizeErrorGroupID(" " + full + " ")
	if err != nil || got != strings.ToLower(full) {
		t.Fatalf("NormalizeErrorGroupID(full) = %q, %v", got, err)
	}
	for _, bad := range []string{"", "err_a959", "a95936e78b4b51bf4abdbb64d45624ca804c2f4a", "err_z95936e78b4b51bf", "../errors"} {
		if _, err := lib.NormalizeErrorGroupID(bad); err == nil {
			t.Errorf("NormalizeErrorGroupID(%q) accepted", bad)
		} else if !strings.Contains(err.Error(), "err_<16 hex>") {
			t.Errorf("error should name err_<16 hex>: %v", err)
		}
	}
}

func TestErrorsNormalizeAppID(t *testing.T) {
	full := "APP_0123456789ABCDEF"
	got, err := lib.NormalizeErrorAppID(" " + full + " ")
	if err != nil || got != strings.ToLower(full) {
		t.Fatalf("NormalizeErrorAppID(full) = %q, %v", got, err)
	}
	if _, err := lib.NormalizeErrorAppID("err_0123456789abcdef"); err == nil {
		t.Error("err_ key accepted as app key")
	}
}

func TestErrorsNormalizeEventID(t *testing.T) {
	got, err := lib.NormalizeErrorEventID("CD3DC8B6-CFFB-41E4-163D-CBD857CA87DA")
	if err != nil || got != "cd3dc8b6cffb41e4163dcbd857ca87da" {
		t.Fatalf("NormalizeErrorEventID(uuid) = %q, %v", got, err)
	}
	if _, err := lib.NormalizeErrorEventID("cd3dc8b6"); err == nil {
		t.Error("short event id accepted")
	}
}

func TestErrorsParseLookback(t *testing.T) {
	cases := map[string]time.Duration{
		"30s":   30 * time.Second,
		"15m":   15 * time.Minute,
		"24h":   24 * time.Hour,
		"7d":    7 * 24 * time.Hour,
		"2w":    14 * 24 * time.Hour,
		"1d12h": 36 * time.Hour,
		"1h30m": 90 * time.Minute,
	}
	for in, want := range cases {
		got, err := lib.ParseLookback(in)
		if err != nil || got != want {
			t.Errorf("ParseLookback(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0h", "7", "d", "-1h", "1y", "1.5h"} {
		if _, err := lib.ParseLookback(bad); err == nil {
			t.Errorf("ParseLookback(%q) accepted", bad)
		}
	}
}

func TestErrorsDecodeDetail(t *testing.T) {
	body := `{
		"key": "err_a95936e78b4b51bf",
		"app": {"key": "app_0123456789abcdef", "name": "Billing API"},
		"title": "T", "culprit": "jobs.py", "type": "ValueError", "level": "error",
		"fingerprint": "a95936e78b4b51bf4abdbb64d45624ca",
		"event_count": 3,
		"environments": [{"key": "production", "name": "Production", "status": "open", "event_count": 3}],
		"sparkline": [{"timestamp": "2026-10-29T02:00:00Z", "count": 2}],
		"latest_event": {
			"event_id": "cd3dc8b6cffb41e4163dcbd857ca87da",
			"group_key": "err_a95936e78b4b51bf",
			"app": {"key": "app_0123456789abcdef", "name": "Billing API"},
			"environment": {"key": "production", "name": "Production"},
			"handled": false,
			"exception": {"type": "ValueError", "value": "boom", "module": "builtins"},
			"tags": {"exit_code": "1"},
			"extra": {"step": "parse"},
			"fingerprint_parts": ["{{ default }}"],
			"payload": {"exception": {"values": []}}
		}
	}`
	var d lib.ErrorGroupDetail
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	if d.Key != "err_a95936e78b4b51bf" || d.EventCount != 3 || d.App.Key != "app_0123456789abcdef" {
		t.Errorf("group fields = %+v", d.ErrorGroup)
	}
	if len(d.Environments) != 1 || d.Environments[0].Status != "open" {
		t.Errorf("environments = %+v", d.Environments)
	}
	if len(d.Sparkline) != 1 || d.Sparkline[0].Count != 2 || d.Sparkline[0].Timestamp != "2026-10-29T02:00:00Z" {
		t.Errorf("sparkline = %+v", d.Sparkline)
	}
	ev := d.LatestEvent
	if ev == nil || ev.EventID != "cd3dc8b6cffb41e4163dcbd857ca87da" || ev.Environment == nil || ev.Environment.Key != "production" {
		t.Fatalf("latest_event = %+v", ev)
	}
	if ev.Exception == nil || ev.Exception.Type != "ValueError" {
		t.Errorf("exception = %+v", ev.Exception)
	}
	if ev.Handled == nil || *ev.Handled {
		t.Errorf("handled = %v", ev.Handled)
	}
	if len(ev.Payload) == 0 {
		t.Error("payload not kept")
	}
}

func assertParams(t *testing.T, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("params = %v, want %v", got, want)
		return
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("param %s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
}
