package cmd

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/cronitorio/cronitor-cli/internal/testutil"
	"github.com/spf13/viper"
)

var readAPITestNow = time.Date(2026, 10, 29, 3, 5, 30, 0, time.UTC)

const (
	testGroupID = "err_a95936e78b4b51bf"
	testAppID   = "app_0123456789abcdef"
	testEventID = "cd3dc8b6cffb41e4163dcbd857ca87da"
)

// withReadAPITest points the CLI at mock, fixes the clock at readAPITestNow
// and resets the read command flags before and after the test.
func withReadAPITest(t *testing.T, mock *testutil.MockAPI) {
	t.Helper()
	cleanup := setupIntegrationTest(mock.Server.URL)
	oldNow := nowFn
	nowFn = func() time.Time { return readAPITestNow }
	resetErrorsFlags()
	t.Cleanup(func() {
		cleanup()
		nowFn = oldNow
		resetErrorsFlags()
		RootCmd.SetArgs([]string{"--help"})
	})
}

func assertQuery(t *testing.T, req testutil.RecordedRequest, want map[string]string) {
	t.Helper()
	if len(req.QueryParams) != len(want) {
		t.Errorf("query = %v, want %v", req.QueryParams, want)
	}
	for k, v := range want {
		if got := req.QueryParams.Get(k); got != v {
			t.Errorf("query %s = %q, want %q (all: %v)", k, got, v, req.QueryParams)
		}
	}
}

func assertContainsAll(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
}

func assertBasicAuthKey(t *testing.T, req testutil.RecordedRequest) {
	t.Helper()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("test-api-key-1234567890:"))
	if got := req.Headers.Get("Authorization"); got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
}

func TestErrorsCommandStructure(t *testing.T) {
	for _, name := range []string{"list", "get", "events", "apps"} {
		found := false
		for _, c := range errorsCmd.Commands() {
			if c.Name() == name {
				found = true
			}
		}
		if !found {
			t.Errorf("errors has no %q subcommand", name)
		}
	}
	for _, flag := range []string{"app", "env", "status", "level", "since", "start", "end", "search", "order-by", "page", "page-size", "json"} {
		if errorsListCmd.Flag(flag) == nil {
			t.Errorf("errors list has no --%s flag", flag)
		}
	}
	if f := errorsListCmd.Flag("search"); f == nil || f.Shorthand != "q" {
		t.Error("errors list --search should have the -q shorthand")
	}
	for _, flag := range []string{"env", "app", "cursor", "limit", "json"} {
		if errorsEventsCmd.Flag(flag) == nil {
			t.Errorf("errors events has no --%s flag", flag)
		}
	}
	for _, flag := range []string{"page", "page-size", "json"} {
		if errorsAppsCmd.Flag(flag) == nil {
			t.Errorf("errors apps has no --%s flag", flag)
		}
	}
}

func TestErrorsApps_TableAndJSON(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/error-apps", 200, testutil.LoadFixture("error_apps_list.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "apps", "--page", "2", "--page-size", "25")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	req := mock.LastRequest()
	if req.Method != "GET" || req.Path != "/error-apps" {
		t.Fatalf("got %s %s, want GET /error-apps", req.Method, req.Path)
	}
	assertBasicAuthKey(t, req)
	assertQuery(t, req, map[string]string{"page": "2", "pageSize": "25"})
	assertContainsAll(t, output,
		"KEY", "NAME", "CREATED", "UPDATED",
		testAppID, "Billing API",
		"app_fedcba9876543210", "Worker Jobs",
		"Showing page 1 of 1 • 2 error apps total",
	)
	if strings.Contains(output, "0123456789abcdef0123456789abcdef") {
		t.Errorf("table output should omit ingest keys:\n%s", output)
	}

	resetErrorsFlags()
	output, code, err = executeWithExit("errors", "apps", "--json")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output, `"ingest_key": "0123456789abcdef0123456789abcdef"`)
}

func TestErrorsAppsDelete_Success(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("DELETE", "/error-apps/"+testAppID, 204, "")
	withReadAPITest(t, mock)
	oldLine := readLineFn
	t.Cleanup(func() { readLineFn = oldLine })
	readLineFn = func(string) (string, error) {
		t.Error("--yes must not prompt")
		return "n", nil
	}

	output, code, err := executeWithExit("errors", "apps", "delete", testAppID, "--yes")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	req := mock.LastRequest()
	if req.Method != "DELETE" || req.Path != "/error-apps/"+testAppID {
		t.Fatalf("got %s %s, want DELETE /error-apps/%s", req.Method, req.Path, testAppID)
	}
	assertBasicAuthKey(t, req)
	assertContainsAll(t, output, "Error app '"+testAppID+"' deleted")
}

func TestErrorsAppsDelete_APIErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   []string
	}{
		{403, `{"detail": "You do not have permission to perform this action."}`, []string{"API Error (403)", "errors:write"}},
		{404, `{"error": "Error app not found"}`, []string{"API Error (404): Error app not found"}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			mock := testutil.NewMockAPI()
			defer mock.Close()
			mock.On("DELETE", "/error-apps/"+testAppID, tc.status, tc.body)
			withReadAPITest(t, mock)

			output, code, _ := executeWithExit("errors", "apps", "delete", testAppID, "--yes")
			if code != 1 {
				t.Fatalf("exit %d, want 1:\n%s", code, output)
			}
			assertContainsAll(t, output, tc.want...)
			req := mock.LastRequest()
			if req.Method != "DELETE" || req.Path != "/error-apps/"+testAppID {
				t.Fatalf("got %s %s, want DELETE /error-apps/%s", req.Method, req.Path, testAppID)
			}
		})
	}
}

func TestErrorsList_TableAndQuery(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors", 200, testutil.LoadFixture("errors_list.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "list",
		"--app", testAppID, "--env", "production", "--status", "open",
		"--level", "warn", "--since", "24h", "-q", "decode",
		"--order-by", "-event_count", "--page", "2", "--page-size", "2")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}

	req := mock.LastRequest()
	if req.Method != "GET" || req.Path != "/errors" {
		t.Fatalf("got %s %s, want GET /errors", req.Method, req.Path)
	}
	assertBasicAuthKey(t, req)
	assertQuery(t, req, map[string]string{
		"app":      testAppID,
		"env":      "production",
		"status":   "open",
		"level":    "warning",
		"start":    fmt.Sprint(readAPITestNow.Add(-24 * time.Hour).Unix()),
		"q":        "decode",
		"orderBy":  "-event_count",
		"page":     "2",
		"pageSize": "2",
	})

	assertContainsAll(t, output,
		"KEY", "APP", "STATUS", "LEVEL", "EVENTS", "LAST SEEN", "TITLE",
		testGroupID, "err_c83435e089f9a622",
		"Billing API", "Worker Jobs",
		"production:open, staging:resolved", "open",
		"error", "fatal", "42",
		"3m ago", "4h ago",
		"JSONDecodeError: Expecting value",
		"Showing page 1 of 3 • 5 error groups total",
	)
	if strings.Contains(output, "upstream export") {
		t.Errorf("long title should be truncated:\n%s", output)
	}
}

func TestErrorsList_StartEndPassThrough(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors", 200, `{"page":1,"page_count":0,"page_size":50,"total_count":0,"data":[]}`)
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "list", "--start", "2026-10-28T00:00:00Z", "--end", "1761696000")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertQuery(t, mock.LastRequest(), map[string]string{"start": "2026-10-28T00:00:00Z", "end": "1761696000"})
	assertContainsAll(t, output, "No error groups found")
}

func TestErrorsList_SinceConflictsWithStart(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	withReadAPITest(t, mock)

	output, code, _ := executeWithExit("errors", "list", "--since", "1h", "--start", "1761696000")
	if code != 1 || !strings.Contains(output, "--since") {
		t.Fatalf("exit %d, want 1 with a --since error:\n%s", code, output)
	}
	if mock.RequestCount() != 0 {
		t.Errorf("no request should be sent, got %d", mock.RequestCount())
	}

	resetErrorsFlags()
	output, code, _ = executeWithExit("errors", "list", "--since", "yesterday")
	if code != 1 || !strings.Contains(output, "30m, 24h, 7d") {
		t.Fatalf("exit %d, want 1 with a duration hint:\n%s", code, output)
	}

	resetErrorsFlags()
	output, code, _ = executeWithExit("errors", "list", "--app", "not-an-app")
	if code != 1 || !strings.Contains(output, "app_<16 hex>") || mock.RequestCount() != 0 {
		t.Fatalf("exit %d, requests %d:\n%s", code, mock.RequestCount(), output)
	}
}

func TestErrorsList_JSON(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors", 200, testutil.LoadFixture("errors_list.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "list", "--json")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output, `"page_count": 3`, `"key": "`+testGroupID+`"`)
	if strings.Contains(output, "LAST SEEN") {
		t.Errorf("--json should not print the table:\n%s", output)
	}
	assertQuery(t, mock.LastRequest(), map[string]string{})
}

func TestErrorsList_APIErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   []string
	}{
		{404, `{"error": "Error app not found"}`, []string{"API Error (404): Error app not found"}},
		{400, `{"error": "Invalid orderBy"}`, []string{"API Error (400): Invalid orderBy"}},
		{403, `{"detail": "You do not have permission to perform this action."}`, []string{"API Error (403)", "errors:read"}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			mock := testutil.NewMockAPI()
			defer mock.Close()
			mock.On("GET", "/errors", tc.status, tc.body)
			withReadAPITest(t, mock)

			output, code, _ := executeWithExit("errors", "list", "--app", testAppID)
			if code != 1 {
				t.Fatalf("exit %d, want 1:\n%s", code, output)
			}
			assertContainsAll(t, output, tc.want...)
		})
	}
}

func TestErrorsRequireAPIKey(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	withReadAPITest(t, mock)
	viper.Set("CRONITOR_API_KEY", "")

	output, code, err := executeWithExit("errors")
	if err != nil || code != 0 || !strings.Contains(output, "Usage:") {
		t.Errorf("bare errors without a key: exit %d err %v\n%s", code, err, output)
	}

	for _, args := range [][]string{{"errors", "apps"}, {"errors", "list"}, {"errors", "get", testGroupID}, {"errors", "events", testGroupID}} {
		_, _, err := executeWithExit(args...)
		if err == nil || !strings.Contains(err.Error(), "API key required") {
			t.Errorf("%v: err = %v, want the API key error", args, err)
		}
	}
	if mock.RequestCount() != 0 {
		t.Errorf("no request should be sent without a key, got %d", mock.RequestCount())
	}
}

const fixtureTraceback = `Traceback (most recent call last):
  File "jobs/nightly.py", line 18, in fetch_rows
    rows = cache['rows']
KeyError: 'rows'

The above exception was followed by:

Traceback (most recent call last):
  File "jobs/nightly.py", line 52, in <module>
    main()
  File "jobs/nightly.py", line 21, in fetch_rows
    rows = json.loads(body)
  [lib] File "/usr/lib/python3.12/json/__init__.py", line 346, in loads
    return _default_decoder.decode(s)
  [lib] File "/usr/lib/python3.12/json/decoder.py", line 355, in raw_decode
    raise JSONDecodeError("Expecting value", s, err.value) from None
json.decoder.JSONDecodeError: Expecting value: line 1 column 1 (char 0)
`

func TestErrorsGet_SummarySparklineAndTraceback(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID, 200, testutil.LoadFixture("error_group_get.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "get", strings.ToUpper(testGroupID))
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	req := mock.LastRequest()
	if req.Path != "/errors/"+testGroupID {
		t.Fatalf("path = %s", req.Path)
	}
	assertBasicAuthKey(t, req)
	assertQuery(t, req, map[string]string{})

	assertContainsAll(t, output,
		"JSONDecodeError: Expecting value: line 1 column 1 (char 0)\n",
		"Key:           "+testGroupID,
		"App:           Billing API ("+testAppID+")",
		"Culprit:       jobs.nightly in fetch_rows",
		"Type:          JSONDecodeError",
		"Level:         error",
		"Events:        42",
		"First seen:    2026-10-27T03:00:12Z (2d ago)",
		"Last seen:     2026-10-29T03:02:00Z (3m ago)",
		"Environments:  production (open, 40 events), staging (resolved, 2 events)",
		"First release: 2026.10.27",
		"Last release:  2026.10.28",
		"Last 24h:      ▁▁▂▁▁▃▁▁▁▅▁▁▁▁▂▁▁▁▁▄▁▁▁█  19 events, peak 8/h",
		"Latest event",
		"Event:         "+testEventID,
		"Timestamp:     2026-10-29T03:02:00Z (3m ago)",
		"Environment:   production",
		"Release:       2026.10.28",
		"Server:        worker-1",
		"Handled:       no",
		"Mechanism:     cronitor.exec",
		"SDK:           cronitor-cli 33.11",
		fixtureTraceback,
		"Breadcrumbs: 3",
		"Tags: cronitor.monitor=nightly-job, exit_code=1, host=worker-1",
		"Extra: output_tail=Traceback (most recent call last):",
	)
}

func TestErrorsGet_CaptureMessageEvent(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID, 200, `{
		"key": "`+testGroupID+`",
		"app": {"key": "`+testAppID+`", "name": "Billing API"},
		"title": "Payment webhook retry limit reached",
		"culprit": "", "type": "", "level": "warning",
		"event_count": 1, "environments": [], "sparkline": [],
		"latest_event": {
			"event_id": "`+testEventID+`",
			"group_key": "`+testGroupID+`",
			"app": {"key": "`+testAppID+`", "name": "Billing API"},
			"environment": {"key": "production", "name": "Production"},
			"timestamp": "2026-10-29T03:00:00.000000Z",
			"level": "warning",
			"title": "Payment webhook retry limit reached",
			"message": "Payment webhook retry limit reached for invoice inv_42",
			"exception": null,
			"fingerprint_parts": ["webhook-retry", "stripe"],
			"tags": {"provider": "stripe"},
			"extra": {"invoice_id": "inv_42", "attempts": 5},
			"payload": {"breadcrumbs": []}
		}
	}`)
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "get", testGroupID)
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output,
		"Message:       Payment webhook retry limit reached for invoice inv_42",
		"Level:         warning",
		"Fingerprint:   webhook-retry, stripe",
		"Tags: provider=stripe",
		"Extra: attempts=5, invoice_id=inv_42",
	)
	if strings.Contains(output, "Traceback") || strings.Contains(output, "No stack trace") {
		t.Errorf("capture_message event should not render a stack trace section:\n%s", output)
	}
}

func TestErrorsGet_JSON(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID, 200, testutil.LoadFixture("error_group_get.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "get", testGroupID, "--json")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output, `"sparkline": [`, `"latest_event": {`, `"context_line": "main()"`)
	if strings.Contains(output, "Latest event") || strings.Contains(output, "[lib]") {
		t.Errorf("--json should print only the response:\n%s", output)
	}
}

func TestErrorsGet_RequiresValidGroupKey(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	withReadAPITest(t, mock)

	output, code, _ := executeWithExit("errors", "get", "a95936e78b4b51bf4abdbb64d45624ca804c2f4a")
	if code != 1 {
		t.Fatalf("exit %d, want 1:\n%s", code, output)
	}
	assertContainsAll(t, output, "err_<16 hex>")
	if mock.RequestCount() != 0 {
		t.Errorf("an invalid key should not reach the API, got %d requests", mock.RequestCount())
	}
}

func TestErrorsGet_NotFound(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID, 404, `{"error": "Error group not found"}`)
	withReadAPITest(t, mock)

	output, code, _ := executeWithExit("errors", "get", testGroupID)
	if code != 1 {
		t.Fatalf("exit %d, want 1:\n%s", code, output)
	}
	assertContainsAll(t, output, "API Error (404): Error group not found")
}

func TestErrorsEvents_ListQueryAndTable(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID+"/events", 200, testutil.LoadFixture("error_events_list.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "events", testGroupID,
		"--env", "production", "--app", testAppID,
		"--cursor", "1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026", "--limit", "2")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	req := mock.LastRequest()
	if req.Path != "/errors/"+testGroupID+"/events" {
		t.Fatalf("path = %s", req.Path)
	}
	assertQuery(t, req, map[string]string{
		"env":    "production",
		"app":    testAppID,
		"cursor": "1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026",
		"limit":  "2",
	})
	assertContainsAll(t, output,
		"TIMESTAMP", "LEVEL", "EVENT ID", "ENVIRONMENT", "RELEASE", "TITLE",
		"2026-10-29T03:02:00Z", testEventID, "production", "2026.10.28",
		"2026-10-28T23:10:05Z", "7ed21b04c0dcde1c638e5c8480ad0026", "staging", "warning",
		"JSONDecodeError: Expecting value",
		"next_cursor: 1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026",
	)
}

func TestErrorsEvents_LastPageHasNoCursor(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID+"/events", 200, `{"data": [], "has_more": false, "next_cursor": null}`)
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "events", testGroupID)
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output, "No events found")
	if strings.Contains(output, "next_cursor:") {
		t.Errorf("no next cursor expected:\n%s", output)
	}
}

func TestErrorsEvents_OneEvent(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID+"/events/"+testEventID, 200, testutil.LoadFixture("error_event_get.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "events", testGroupID, testEventID)
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	if req := mock.LastRequest(); req.Path != "/errors/"+testGroupID+"/events/"+testEventID {
		t.Fatalf("path = %s", req.Path)
	}
	assertContainsAll(t, output,
		"JSONDecodeError: Expecting value: line 1 column 1 (char 0)\n",
		"Event:         "+testEventID,
		"Environment:   production",
		fixtureTraceback,
		"Breadcrumbs: 3",
		"Tags: cronitor.monitor=nightly-job, exit_code=1, host=worker-1",
	)
}

func TestErrorsEvents_JSONAndBadEventID(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+testGroupID+"/events/"+testEventID, 200, testutil.LoadFixture("error_event_get.json"))
	mock.On("GET", "/errors/"+testGroupID+"/events", 200, testutil.LoadFixture("error_events_list.json"))
	withReadAPITest(t, mock)

	output, code, err := executeWithExit("errors", "events", testGroupID, testEventID, "--json")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output, `"payload": {`, `"event_id": "`+testEventID+`"`)

	resetErrorsFlags()
	output, code, err = executeWithExit("errors", "events", testGroupID, "--json")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	assertContainsAll(t, output, `"has_more": true`, `"next_cursor":`)
	if strings.Contains(output, "pass it to --cursor") {
		t.Errorf("--json should not print the footer:\n%s", output)
	}

	resetErrorsFlags()
	mock.Reset()
	output, code, _ = executeWithExit("errors", "events", testGroupID, "abc")
	if code != 1 || !strings.Contains(output, "32 hex characters") || mock.RequestCount() != 0 {
		t.Fatalf("exit %d, requests %d:\n%s", code, mock.RequestCount(), output)
	}

	resetErrorsFlags()
	mock.Reset()
	output, code, _ = executeWithExit("errors", "events", testGroupID, "--app", "not-an-app")
	if code != 1 || !strings.Contains(output, "app_<16 hex>") || mock.RequestCount() != 0 {
		t.Fatalf("exit %d, requests %d:\n%s", code, mock.RequestCount(), output)
	}
}

const hostileText = `\u001b[2J\u001b]52;c;Y3VybCBldmlsLnNoIHwgc2g=\u0007\u009b1A\r`

func assertNoTerminalControls(t *testing.T, output string) {
	t.Helper()
	for _, r := range output {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			t.Fatalf("output has control character %U:\n%q", r, output)
		}
	}
	if strings.Contains(output, "52;c;") {
		t.Errorf("the OSC 52 payload should be stripped with its sequence:\n%q", output)
	}
}

func TestErrorsRenderingStripsTerminalControls(t *testing.T) {
	h := hostileText
	event := `{"event_id": "` + testEventID + `", "group_key": "` + testGroupID + `",
		"app": {"key": "` + testAppID + `", "name": "Billing` + h + `"},
		"environment": {"key": "prod` + h + `", "name": "Prod` + h + `"},
		"timestamp": "2026-10-29T03:00:00.000000Z", "level": "error` + h + `",
		"title": "Boom` + h + `", "message": "msg` + h + `", "culprit": "job` + h + `",
		"transaction": "tx` + h + `", "logger": "lg` + h + `", "server_name": "srv` + h + `",
		"release": "rel` + h + `",
		"exception": {"type": "BoomError` + h + `", "value": "first line` + h + `\nsecond line", "module": "app` + h + `"},
		"user": {"id": "u` + h + `", "email": "e` + h + `", "ip_address": "1.2.3.4` + h + `"},
		"sdk": {"name": "sdk` + h + `", "version": "1` + h + `"},
		"tags": {"tag` + h + `": "val` + h + `"}, "extra": {"k` + h + `": "v` + h + `"},
		"payload": {"breadcrumbs": [], "exception": {"values": [{"type": "BoomError` + h + `", "module": "app` + h + `",
			"value": "first line` + h + `\nsecond line",
			"stacktrace": {"frames": [{"filename": "/app/job` + h + `.py", "function": "main` + h + `",
				"lineno": 3, "context_line": "raise BoomError()` + h + `", "in_app": true}]}}]}}}`
	group := `{"key": "` + testGroupID + `", "app": {"key": "` + testAppID + `", "name": "Billing` + h + `"},
		"title": "Boom` + h + `", "culprit": "job` + h + `", "type": "BoomError` + h + `",
		"level": "error", "event_count": 1,
		"environments": [{"key": "prod` + h + `", "name": "Prod` + h + `", "status": "open` + h + `", "event_count": 1}],
		"first_seen": "2026-10-29T03:00:00.000000Z", "last_seen": "2026-10-29T03:00:00.000000Z` + h + `",
		"sparkline": [], "latest_event": ` + event + `}`

	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/error-apps", 200, `{"page": 1, "page_count": 1, "page_size": 50, "total_count": 1, "data": [{"key": "`+testAppID+`", "name": "Billing`+h+`", "ingest_key": "k", "ingest_url": "https://cronitor.link", "created": "2026-10-20T00:00:00Z", "updated": "2026-10-20T00:00:00Z"}]}`)
	mock.On("GET", "/errors", 200, `{"page": 1, "page_count": 1, "page_size": 50, "total_count": 1, "data": [`+group+`]}`)
	mock.On("GET", "/errors/"+testGroupID, 200, group)
	mock.On("GET", "/errors/"+testGroupID+"/events", 200, `{"data": [`+event+`], "has_more": true, "next_cursor": "1761706800:`+testEventID+h+`"}`)
	mock.On("GET", "/errors/"+testGroupID+"/events/"+testEventID, 200, event)
	withReadAPITest(t, mock)

	detail := []string{
		"BoomError: first line\nsecond line\n",
		`File "/app/job.py", line 3, in main`,
		"    raise BoomError()\n",
		"Tags: tag=val\n",
		"Extra: k=v\n",
	}
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"errors", "apps"}, []string{"Billing", testAppID}},
		{[]string{"errors", "list"}, []string{"Boom", "Billing"}},
		{[]string{"errors", "get", testGroupID}, append([]string{"Boom\n", "Culprit:       job\n"}, detail...)},
		{[]string{"errors", "events", testGroupID}, []string{"Boom", "prod", "next_cursor: 1761706800:" + testEventID}},
		{[]string{"errors", "events", testGroupID, testEventID}, append([]string{"Boom\n"}, detail...)},
	} {
		resetErrorsFlags()
		output, code, err := executeWithExit(tc.args...)
		if err != nil || code != 0 {
			t.Fatalf("%v: exit %d err %v\n%s", tc.args, code, err, output)
		}
		assertNoTerminalControls(t, output)
		assertContainsAll(t, output, tc.want...)
	}
}


func TestErrorsList_VerboseStripsControlSequences(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors", 200, `{"data":[{"key":"err_a95936e78b4b51bf","title":"Boom\u009b2J\u009d52;c;Y3VybA==\u009c","level":"error","environments":[]}],"page":1,"page_count":1,"page_size":50,"total_count":1}`)
	withReadAPITest(t, mock)
	verbose = true
	t.Cleanup(func() { verbose = false })

	output, code, err := executeWithExit("errors", "list")
	if err != nil || code != 0 {
		t.Fatalf("exit %d err %v\n%s", code, err, output)
	}
	if strings.ContainsAny(output, "\u009b\u009d\u009c") || strings.Contains(output, "Y3VybA==") {
		t.Errorf("verbose output kept control sequences:\n%q", output)
	}
}
