package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssueCommandStructure(t *testing.T) {
	subcommands := []string{"list", "get", "create", "update", "resolve", "delete", "bulk"}

	for _, name := range subcommands {
		found := false
		for _, cmd := range issueCmd.Commands() {
			if cmd.Name() == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected subcommand '%s' not found in issue command", name)
		}
	}
}

func TestIssuePersistentFlags(t *testing.T) {
	flags := []string{"page", "page-size", "format", "output"}

	for _, flag := range flags {
		if issueCmd.PersistentFlags().Lookup(flag) == nil {
			t.Errorf("Expected persistent flag '--%s' not found in issue command", flag)
		}
	}
}

func TestIssueListCommandFlags(t *testing.T) {
	flags := []string{"state", "severity", "monitor", "group", "tag", "env", "search", "time", "order-by"}

	for _, flag := range flags {
		if issueListCmd.Flags().Lookup(flag) == nil {
			t.Errorf("Expected flag '--%s' not found in issue list command", flag)
		}
	}
}

func TestIssueCreateCommandFlags(t *testing.T) {
	flags := []string{"data"}

	for _, flag := range flags {
		if issueCreateCmd.Flags().Lookup(flag) == nil {
			t.Errorf("Expected flag '--%s' not found in issue create command", flag)
		}
	}
}

func TestIssueUpdateCommandFlags(t *testing.T) {
	flags := []string{"data"}

	for _, flag := range flags {
		if issueUpdateCmd.Flags().Lookup(flag) == nil {
			t.Errorf("Expected flag '--%s' not found in issue update command", flag)
		}
	}
}

func TestIssueResolveExists(t *testing.T) {
	// Resolve is a convenience command that sets state to resolved
	if issueResolveCmd == nil {
		t.Error("issueResolveCmd should exist")
	}
	if issueResolveCmd.Args == nil {
		t.Error("issueResolveCmd should require args")
	}
}

func TestIssueListExpansionFlags(t *testing.T) {
	flags := []string{"with-statuspage-details", "with-monitor-details", "with-alert-details", "with-component-details"}

	for _, flag := range flags {
		if issueListCmd.Flags().Lookup(flag) == nil {
			t.Errorf("Expected flag '--%s' not found in issue list command", flag)
		}
	}
}

func TestIssueGetExpansionFlags(t *testing.T) {
	flags := []string{"with-statuspage-details", "with-monitor-details", "with-alert-details", "with-component-details"}

	for _, flag := range flags {
		if issueGetCmd.Flags().Lookup(flag) == nil {
			t.Errorf("Expected flag '--%s' not found in issue get command", flag)
		}
	}
}

func TestIssueBulkCommandFlags(t *testing.T) {
	flags := []string{"action", "issues", "state", "assign-to"}

	for _, flag := range flags {
		if issueBulkCmd.Flags().Lookup(flag) == nil {
			t.Errorf("Expected flag '--%s' not found in issue bulk command", flag)
		}
	}
}

func TestIssueResolveBulkEndpoint(t *testing.T) {
	var postBody map[string]interface{}
	var gotGet, gotPost bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/issues/iss-1":
			gotGet = true
			w.WriteHeader(200)
			_, _ = io.WriteString(w, `{"key":"iss-1"}`)
		case r.Method == "POST" && r.URL.Path == "/issues/bulk":
			gotPost = true
			raw, _ := io.ReadAll(r.Body)
			postBody = nil
			_ = json.Unmarshal(raw, &postBody)
			w.WriteHeader(200)
			_, _ = io.WriteString(w, `{"reset_monitors":{"iss-1":["mon-a","mon-b"]}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()

	cleanup := setupIntegrationTest(server.URL)
	defer func() {
		cleanup()
		issueFormat = ""
		issueOutput = ""
		issueResolveNoReset = false
		RootCmd.SetArgs([]string{"--help"})
	}()

	for _, tc := range []struct {
		name        string
		args        []string
		wantNoReset bool
	}{
		{name: "default", args: []string{"issue", "resolve", "iss-1"}},
		{name: "no-reset", args: []string{"issue", "resolve", "iss-1", "--no-reset"}, wantNoReset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotGet, gotPost, postBody = false, false, nil
			issueFormat = ""
			issueOutput = ""
			issueResolveNoReset = false

			out, err := executeCmd(tc.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v\nout=%s", err, out)
			}
			if !gotGet || !gotPost {
				t.Fatalf("expected GET /issues/iss-1 and POST /issues/bulk, got GET=%v POST=%v", gotGet, gotPost)
			}
			issues, _ := postBody["issues"].([]interface{})
			if postBody["action"] != "change_state" || postBody["state"] != "resolved" || len(issues) != 1 || issues[0] != "iss-1" {
				t.Errorf("unexpected payload: %v", postBody)
			}
			v, hasReset := postBody["reset_monitors"]
			if tc.wantNoReset {
				if !hasReset || v != false {
					t.Errorf("expected reset_monitors=false, got %v", postBody)
				}
			} else {
				if hasReset {
					t.Errorf("expected reset_monitors omitted, got %v", postBody)
				}
				if !strings.Contains(out, "Reset monitors: mon-a, mon-b") {
					t.Errorf("expected reset monitors line in output:\n%s", out)
				}
			}
		})
	}
}
