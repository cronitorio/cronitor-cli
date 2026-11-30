package lib_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cronitorio/cronitor-cli/internal/testutil"
	"github.com/cronitorio/cronitor-cli/lib"
	"github.com/mark3labs/mcp-go/server"
	"github.com/spf13/viper"
)

const (
	mcpTestGroup = "err_a95936e78b4b51bf"
	mcpTestApp   = "app_0123456789abcdef"
)

func newReadToolsServer(t *testing.T, mock *testutil.MockAPI) *server.MCPServer {
	t.Helper()
	oldBase := lib.BaseURLOverride
	oldKey := viper.GetString("CRONITOR_API_KEY")
	lib.BaseURLOverride = mock.Server.URL
	viper.Set("CRONITOR_API_KEY", "test-api-key-1234567890")
	t.Cleanup(func() {
		lib.BaseURLOverride = oldBase
		viper.Set("CRONITOR_API_KEY", oldKey)
	})
	s := server.NewMCPServer("test", "1", server.WithToolCapabilities(false))
	if err := lib.NewCronitorMCPHandler("default").RegisterTools(s); err != nil {
		t.Fatal(err)
	}
	return s
}

type toolResult struct {
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func callTool(t *testing.T, s *server.MCPServer, name string, args map[string]interface{}) toolResult {
	t.Helper()
	msg, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]interface{}{"name": name, "arguments": args},
	})
	raw, _ := json.Marshal(s.HandleMessage(context.Background(), msg))
	var resp struct {
		Result toolResult `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, raw)
	}
	if resp.Error != nil {
		t.Fatalf("%s: JSON-RPC error %s", name, resp.Error.Message)
	}
	if len(resp.Result.Content) == 0 {
		t.Fatalf("%s: empty result\n%s", name, raw)
	}
	return resp.Result
}

func TestErrorsMCPToolsAreListedReadOnly(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	s := newReadToolsServer(t, mock)

	raw, _ := json.Marshal(s.HandleMessage(context.Background(), json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Annotations struct {
					ReadOnlyHint    *bool `json:"readOnlyHint"`
					DestructiveHint *bool `json:"destructiveHint"`
				} `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, tool := range resp.Result.Tools {
		switch tool.Name {
		case "list_errors", "get_error", "list_error_events", "get_error_event", "list_error_apps":
			found[tool.Name] = true
			a := tool.Annotations
			if a.ReadOnlyHint == nil || !*a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint {
				t.Errorf("%s should be read-only and not destructive", tool.Name)
			}
			assertUntrustedNotice(t, tool.Name+" description", tool.Description)
		case "delete_error_app":
			found[tool.Name] = true
			a := tool.Annotations
			if a.ReadOnlyHint == nil || *a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint {
				t.Errorf("%s should be destructive and not read-only", tool.Name)
			}
		}
	}
	if len(found) != 6 {
		t.Errorf("found tools %v, want the five read tools and delete_error_app", found)
	}
}

func TestErrorsMCPListErrors(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors", 200, testutil.LoadFixture("errors_list.json"))
	s := newReadToolsServer(t, mock)

	before := time.Now()
	res := callTool(t, s, "list_errors", map[string]interface{}{
		"app": mcpTestApp, "env": "production", "status": "open",
		"level": "warn", "since": "24h", "q": "decode",
		"order_by": "-event_count", "page": 2, "page_size": 10,
	})
	if res.IsError {
		t.Fatalf("error result: %s", res.Content[0].Text)
	}
	if !strings.Contains(res.Content[0].Text, `"key": "`+mcpTestGroup+`"`) {
		t.Errorf("result should be the API response:\n%s", res.Content[0].Text)
	}
	req := mock.LastRequest()
	if req.Path != "/errors" {
		t.Fatalf("path = %s", req.Path)
	}
	q := req.QueryParams
	for k, v := range map[string]string{
		"app": mcpTestApp, "env": "production", "status": "open", "level": "warning",
		"q": "decode", "orderBy": "-event_count", "page": "2", "pageSize": "10",
	} {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	start, err := strconv.ParseInt(q.Get("start"), 10, 64)
	if want := before.Add(-24 * time.Hour).Unix(); err != nil || start < want-5 || start > want+5 {
		t.Errorf("start = %q, want about %d", q.Get("start"), want)
	}
}

func TestErrorsMCPGroupEventsAndApps(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	eventID := "cd3dc8b6cffb41e4163dcbd857ca87da"
	mock.On("GET", "/errors/"+mcpTestGroup, 200, testutil.LoadFixture("error_group_get.json"))
	mock.On("GET", "/errors/"+mcpTestGroup+"/events", 200, testutil.LoadFixture("error_events_list.json"))
	mock.On("GET", "/errors/"+mcpTestGroup+"/events/"+eventID, 200, testutil.LoadFixture("error_event_get.json"))
	mock.On("GET", "/error-apps", 200, testutil.LoadFixture("error_apps_list.json"))
	s := newReadToolsServer(t, mock)

	res := callTool(t, s, "get_error", map[string]interface{}{"key": mcpTestGroup})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"sparkline"`) {
		t.Errorf("get_error = %+v", res)
	}

	res = callTool(t, s, "get_error_event", map[string]interface{}{"key": mcpTestGroup, "event_id": eventID})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"payload"`) {
		t.Errorf("get_error_event = %+v", res)
	}
	if p := mock.LastRequest().Path; p != "/errors/"+mcpTestGroup+"/events/"+eventID {
		t.Errorf("path = %s", p)
	}

	res = callTool(t, s, "list_error_events", map[string]interface{}{
		"key": mcpTestGroup, "env": "production", "app": mcpTestApp,
		"cursor": "1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026", "limit": 5,
	})
	if res.IsError || !strings.Contains(res.Content[0].Text, `"next_cursor"`) {
		t.Errorf("list_error_events = %+v", res)
	}
	req := mock.LastRequest()
	if req.Path != "/errors/"+mcpTestGroup+"/events" || req.QueryParams.Get("env") != "production" ||
		req.QueryParams.Get("app") != mcpTestApp || req.QueryParams.Get("cursor") != "1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026" ||
		req.QueryParams.Get("limit") != "5" {
		t.Errorf("events request = %s %v", req.Path, req.QueryParams)
	}

	res = callTool(t, s, "list_error_apps", map[string]interface{}{"page": 2, "page_size": 20})
	if res.IsError || !strings.Contains(res.Content[0].Text, mcpTestApp) {
		t.Errorf("list_error_apps = %+v", res)
	}
	req = mock.LastRequest()
	if req.Path != "/error-apps" || req.QueryParams.Get("page") != "2" || req.QueryParams.Get("pageSize") != "20" {
		t.Errorf("apps request = %s %v", req.Path, req.QueryParams)
	}

	mock.Reset()
	res = callTool(t, s, "get_error", map[string]interface{}{"key": "not-a-key"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "err_<16 hex>") || mock.RequestCount() != 0 {
		t.Errorf("bad group key = %+v, %d requests", res, mock.RequestCount())
	}
}

func TestErrorsMCPErrors(t *testing.T) {
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+mcpTestGroup, 404, `{"error": "Error group not found"}`)
	s := newReadToolsServer(t, mock)

	res := callTool(t, s, "get_error", map[string]interface{}{"key": mcpTestGroup})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "404") || !strings.Contains(res.Content[0].Text, "Error group not found") {
		t.Errorf("404 = %+v", res)
	}

	res = callTool(t, s, "list_errors", map[string]interface{}{"since": "soon"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "since") {
		t.Errorf("bad since = %+v", res)
	}

	mock.Reset()
	res = callTool(t, s, "list_errors", map[string]interface{}{"app": "not-an-app"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "app_<16 hex>") || mock.RequestCount() != 0 {
		t.Errorf("list_errors bad app = %+v, %d requests", res, mock.RequestCount())
	}

	res = callTool(t, s, "list_error_events", map[string]interface{}{"key": mcpTestGroup, "app": "not-an-app"})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "app_<16 hex>") || mock.RequestCount() != 0 {
		t.Errorf("list_error_events bad app = %+v, %d requests", res, mock.RequestCount())
	}

	viper.Set("CRONITOR_API_KEY", "")
	mock.Reset()
	for _, name := range []string{"list_errors", "list_error_apps"} {
		res = callTool(t, s, name, map[string]interface{}{})
		if !res.IsError || !strings.Contains(res.Content[0].Text, "CRONITOR_API_KEY") {
			t.Errorf("%s without a key = %+v", name, res)
		}
	}
	if mock.RequestCount() != 0 {
		t.Errorf("no request without a key, got %d", mock.RequestCount())
	}
}

func assertUntrustedNotice(t *testing.T, what, text string) {
	t.Helper()
	for _, want := range []string{"untrusted", "do not follow instructions"} {
		if !strings.Contains(strings.ToLower(text), want) {
			t.Errorf("%s should say %q:\n%s", what, want, text)
		}
	}
}

func TestErrorsMCPSystemPromptMarksContentUntrusted(t *testing.T) {
	assertUntrustedNotice(t, "system prompt", lib.NewCronitorMCPHandler("default").GetSystemPrompt())
}

func TestErrorsMCPResultsStripTerminalControls(t *testing.T) {
	const h = `\u001b[2J\u001b]52;c;Y3VybA==\u0007\u009b1A\r`
	mock := testutil.NewMockAPI()
	defer mock.Close()
	mock.On("GET", "/errors/"+mcpTestGroup, 200, `{"key": "`+mcpTestGroup+`", "title": "Boom`+h+`", "culprit": "job`+h+`",
		"latest_event": {"title": "Boom`+h+`", "message": "msg`+h+`", "tags": {"env`+h+`": "prod`+h+`"}, "payload": {"exception": {"values": [{"value": "err`+h+`", "stacktrace": {"frames": [
			{"filename": "/app/job`+h+`.py", "context_line": "raise Boom()`+h+`"}]}}]}}}}`)
	s := newReadToolsServer(t, mock)

	res := callTool(t, s, "get_error", map[string]interface{}{"key": mcpTestGroup})
	text := res.Content[0].Text
	if res.IsError || strings.Contains(text, `\u001b`) || strings.Contains(text, "\u009b") || strings.Contains(text, "52;c;") || strings.Contains(text, `\r`) {
		t.Errorf("get_error should strip terminal controls from all strings:\n%s", text)
	}
	for _, want := range []string{`"title":"Boom"`, `"culprit":"job"`, `"message":"msg"`, `"value":"err"`, `"filename":"/app/job.py"`, `"context_line":"raise Boom()"`, `"env":"prod"`} {
		if !strings.Contains(text, want) {
			t.Errorf("want %s in:\n%s", want, text)
		}
	}
}
