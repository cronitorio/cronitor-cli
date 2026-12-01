package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cronitorio/cronitor-cli/internal/testutil"
	"github.com/cronitorio/cronitor-cli/lib"
)

func TestIssueEventsSubscribePostsURLAndPrintsSecret(t *testing.T) {
	const targetURL = "https://example.com/webhooks/cronitor"
	const secret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	var gotMethod, gotPath string
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"url":     targetURL,
			"created": "2026-01-02T03:04:05Z",
			"secret":  secret,
		})
	}))
	defer srv.Close()

	origBase := lib.BaseURLOverride
	origFormat := issueEventsFormat
	origOutput := issueEventsOutput
	lib.BaseURLOverride = srv.URL
	issueEventsFormat = ""
	issueEventsOutput = ""
	defer func() {
		lib.BaseURLOverride = origBase
		issueEventsFormat = origFormat
		issueEventsOutput = origOutput
	}()

	out := testutil.CaptureStdout(func() {
		issueEventsSubscribeCmd.Run(issueEventsSubscribeCmd, []string{targetURL})
	})

	if gotMethod != http.MethodPost || gotPath != "/issue-events" {
		t.Fatalf("request = %s %s, want POST /issue-events", gotMethod, gotPath)
	}
	if gotBody["url"] != targetURL {
		t.Fatalf("body url = %q, want %q", gotBody["url"], targetURL)
	}
	if !strings.Contains(out, targetURL) || !strings.Contains(out, secret) {
		t.Fatalf("output missing url or secret: %q", out)
	}
	if !strings.Contains(out, "X-Cronitor-Signature") || !strings.Contains(out, "X-Cronitor-Event") {
		t.Fatalf("output missing header instructions: %q", out)
	}
}
