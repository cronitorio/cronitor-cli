package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func resetSiteExplainExcludeState() {
	sitePage = 1
	sitePageSize = 0
	siteFormat = ""
	siteOutput = ""
	verbose = false
	viper.Set("CRONITOR_LOG", "")

	for _, name := range []string{
		"site", "metric", "time", "start", "end",
		"baseline-start", "baseline-end", "group-by",
		"bucket", "timezone", "environment", "filter",
	} {
		if flag := siteExplainCmd.Flags().Lookup(name); flag != nil {
			_ = flag.Value.Set(flag.DefValue)
			flag.Changed = false
		}
	}
	for _, name := range []string{
		"dimension", "value", "operator", "reason",
		"no-history", "disabled", "dry-run",
	} {
		if flag := siteExcludeAddCmd.Flags().Lookup(name); flag != nil {
			_ = flag.Value.Set(flag.DefValue)
			flag.Changed = false
		}
	}
	for _, name := range []string{"page", "page-size", "format", "output"} {
		if flag := siteCmd.PersistentFlags().Lookup(name); flag != nil {
			_ = flag.Value.Set(flag.DefValue)
			flag.Changed = false
		}
	}
	for _, c := range []*cobra.Command{
		RootCmd, siteCmd, siteExplainCmd, siteExcludeCmd,
		siteExcludeListCmd, siteExcludeAddCmd, siteExcludeRemoveCmd,
	} {
		if flag := c.Flags().Lookup("help"); flag != nil {
			_ = flag.Value.Set("false")
			flag.Changed = false
		}
	}
}

func TestSiteExplainRequestConstruction(t *testing.T) {
	runExplain := func(t *testing.T, args []string) string {
		t.Helper()
		resetSiteExplainExcludeState()
		t.Cleanup(func() {
			resetSiteExplainExcludeState()
			RootCmd.SetArgs([]string{"--help"})
		})

		var gotBody, gotMethod, gotPath string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			gotMethod = r.Method
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"metric":"session_count","spike":{"value":52},"baseline":{"value":10,"scale":1.0},"change":42,"change_rate":4.2,"dimensions":[],"suggested_filters":[]}}`))
		}))
		t.Cleanup(server.Close)
		t.Cleanup(setupIntegrationTest(server.URL))

		out, err := executeCmd(args...)
		if err != nil {
			t.Fatalf("execute %q: %v\n%s", strings.Join(args, " "), err, out)
		}
		if gotMethod != http.MethodPost || gotPath != "/sites/query" {
			t.Fatalf("request = %s %s, want POST /sites/query", gotMethod, gotPath)
		}
		return gotBody
	}

	t.Run("defaults omit baseline, group_by, and page_size", func(t *testing.T) {
		body := runExplain(t, []string{"site", "explain", "my-site"})
		assertJSONEqual(t, body, `{"aggregate":["session_count"],"kind":"explain","site":"my-site","time":"24h"}`)
	})

	t.Run("explicit metric, baseline, group_by, page_size, and filter", func(t *testing.T) {
		body := runExplain(t, []string{
			"site", "explain",
			"--site", "my-site",
			"--metric", "pageview_count",
			"--time", "7d",
			"--baseline-start", "2025-11-01T00:00:00Z",
			"--baseline-end", "2025-11-08T00:00:00Z",
			"--group-by", "browser",
			"--page-size", "3",
			"--filter", "country_code:eq:US",
		})
		assertJSONEqual(t, body, `{
			"aggregate": ["pageview_count"],
			"baseline_end": "2025-11-08T00:00:00Z",
			"baseline_start": "2025-11-01T00:00:00Z",
			"filters": [{"dimension": "country_code", "operator": "eq", "value": "US"}],
			"group_by": "browser",
			"kind": "explain",
			"page_size": 3,
			"site": "my-site",
			"time": "7d"
		}`)
	})

	t.Run("rejects incomplete baseline bounds", func(t *testing.T) {
		_, err := buildSiteExplainPayload(siteExplainInput{
			Site:          "my-site",
			BaselineStart: "2025-11-01T00:00:00Z",
		})
		if err == nil || !strings.Contains(err.Error(), "--baseline-start and --baseline-end") {
			t.Fatalf("expected paired baseline error, got %v", err)
		}
	})
}

func TestSiteExplainExcludeRuleOutput(t *testing.T) {
	runWithBody := func(t *testing.T, respBody string, args ...string) string {
		t.Helper()
		resetSiteExplainExcludeState()
		t.Cleanup(func() {
			resetSiteExplainExcludeState()
			RootCmd.SetArgs([]string{"--help"})
		})

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(respBody))
		}))
		t.Cleanup(server.Close)
		t.Cleanup(setupIntegrationTest(server.URL))

		out, err := executeCmd(args...)
		if err != nil {
			t.Fatalf("execute %q: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}

	mixedBody := `{
		"data": {
			"metric": "session_count",
			"spike": {"value": 520},
			"baseline": {"value": 100, "scale": 1.0},
			"change": 420,
			"change_rate": 4.2,
			"dimensions": [],
			"suggested_filters": [
				{
					"dimension": "browser",
					"operator": "ne",
					"value": "meta-webindexer",
					"exclude_rule": {"dimension": "browser", "operator": "eq", "value": "meta-webindexer"}
				},
				{
					"dimension": "network_group",
					"operator": "ne",
					"value": "Amazon AWS",
					"exclude_rule": {"dimension": "network_group", "operator": "eq", "value": "Amazon AWS"}
				},
				{
					"dimension": "referrer_hostname",
					"operator": "ne",
					"value": "spam.example",
					"exclude_rule": null
				}
			]
		}
	}`

	t.Run("table output prints exclude add command for non-null exclude_rule", func(t *testing.T) {
		out := runWithBody(t, mixedBody, "site", "explain", "my-site", "--format", "table")

		for _, want := range []string{
			"browser:ne:meta-webindexer",
			"cronitor site exclude add my-site --dimension browser --operator eq --value meta-webindexer",
			"network_group:ne:Amazon AWS",
			"cronitor site exclude add my-site --dimension network_group --operator eq --value 'Amazon AWS'",
			"referrer_hostname:ne:spam.example",
			"cannot be saved as an exclude rule",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("table output missing %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "--operator ne") {
			t.Errorf("table output must use exclude_rule operator, not query-filter ne:\n%s", out)
		}
	})

	t.Run("table output does not print command when exclude_rule is null or absent", func(t *testing.T) {
		body := `{
			"data": {
				"metric": "session_count",
				"spike": {"value": 52},
				"baseline": {"value": 10, "scale": 1.0},
				"change": 42,
				"change_rate": 4.2,
				"dimensions": [],
				"suggested_filters": [
					{"dimension": "referrer_hostname", "operator": "ne", "value": "spam.example", "exclude_rule": null},
					{"dimension": "utm_source", "operator": "ne", "value": "newsletter"}
				]
			}
		}`
		out := runWithBody(t, body, "site", "explain", "my-site", "--format", "table")

		if strings.Contains(out, "cronitor site exclude add") {
			t.Errorf("table output must not print exclude add command when exclude_rule is null or absent:\n%s", out)
		}
		for _, want := range []string{"referrer_hostname:ne:spam.example", "utm_source:ne:newsletter"} {
			if !strings.Contains(out, want) {
				t.Errorf("table output missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("JSON output preserves raw API body including exclude_rule", func(t *testing.T) {
		out := runWithBody(t, mixedBody, "site", "explain", "my-site")
		assertJSONEqual(t, out, mixedBody)
	})
}

func TestSiteExcludeAddDryRun(t *testing.T) {
	resetSiteExplainExcludeState()
	t.Cleanup(func() {
		resetSiteExplainExcludeState()
		RootCmd.SetArgs([]string{"--help"})
	})

	var gotBody, gotMethod, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"dry_run": true,
			"rule": {
				"site": "my-site",
				"dimension": "ip",
				"operator": "eq",
				"value": "203.0.113.10",
				"apply_to_history": false,
				"enabled": true,
				"reason": ""
			},
			"matches": {
				"start": "2025-11-04T00:00:00+00:00",
				"end": "2025-12-04T00:00:00+00:00",
				"sessions": null,
				"events": null
			}
		}`))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(setupIntegrationTest(server.URL))

	out, err := executeCmd("site", "exclude", "add", "my-site", "--dimension", "ip", "--value", "203.0.113.10", "--dry-run")
	if err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	if gotMethod != http.MethodPost || gotPath != "/sites/my-site/exclude_rules" {
		t.Fatalf("request = %s %s, want POST /sites/my-site/exclude_rules", gotMethod, gotPath)
	}
	assertJSONEqual(t, gotBody, `{"dimension":"ip","dry_run":true,"value":"203.0.113.10"}`)
	if strings.Contains(strings.ToLower(out), "created") {
		t.Errorf("dry-run output must not report a created rule:\n%s", out)
	}
	for _, want := range []string{"nothing was saved", "n/a sessions", "n/a events"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, out)
		}
	}
}

func TestSiteExcludeRemove(t *testing.T) {
	resetSiteExplainExcludeState()
	t.Cleanup(func() {
		resetSiteExplainExcludeState()
		RootCmd.SetArgs([]string{"--help"})
	})

	var gotMethod, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(setupIntegrationTest(server.URL))

	out, err := executeCmd("site", "exclude", "remove", "my-site", "rule_abc123")
	if err != nil {
		t.Fatalf("execute: %v\n%s", err, out)
	}
	if gotMethod != http.MethodDelete || gotPath != "/sites/my-site/exclude_rules/rule_abc123" {
		t.Fatalf("request = %s %s, want DELETE /sites/my-site/exclude_rules/rule_abc123", gotMethod, gotPath)
	}
	if !strings.Contains(out, "rule_abc123") {
		t.Errorf("expected confirmation mentioning rule key, got:\n%s", out)
	}
}
