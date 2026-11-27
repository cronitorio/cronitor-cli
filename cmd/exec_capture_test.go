package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cronitorio/cronitor-cli/internal/testutil"
	"github.com/cronitorio/cronitor-cli/lib"
	"github.com/spf13/viper"
)

const captureTestKey = "telemetrykey0123456789abcdef0123"
const captureTestMonitor = "nightly-job"

type decodedEvent struct {
	EventID     string                 `json:"event_id"`
	Timestamp   string                 `json:"timestamp"`
	Platform    string                 `json:"platform"`
	Level       string                 `json:"level"`
	ServerName  string                 `json:"server_name"`
	Environment string                 `json:"environment"`
	Tags        map[string]string      `json:"tags"`
	Extra       map[string]interface{} `json:"extra"`
	SDK         map[string]string      `json:"sdk"`
	Exception   struct {
		Values []struct {
			Type       string `json:"type"`
			Value      string `json:"value"`
			Mechanism  map[string]interface{}
			Stacktrace *struct {
				Frames []lib.Frame `json:"frames"`
			} `json:"stacktrace"`
		} `json:"values"`
	} `json:"exception"`
}

// withCaptureTest points pings, log uploads and envelopes at a mock server
// and restores every global the exec path reads.
func withCaptureTest(t *testing.T) *testutil.MockAPI {
	t.Helper()
	mock := testutil.NewMockAPI()
	mock.On("POST", "/api/envelope", 200, `{"id":"ok"}`)

	oldPingHost, oldBase, oldDev := lib.PingHostOverride, lib.BaseURLOverride, dev
	oldMonitor, oldNoStdout, oldVerbose := monitorCode, noStdoutPassthru, verbose
	oldCapture := captureErrors
	saved := map[string]string{}
	for _, k := range []string{varApiKey, varPingApiKey, varEnv, varHostname, varLog, varPingApiHost} {
		saved[k] = viper.GetString(k)
	}
	t.Cleanup(func() {
		mock.Close()
		lib.PingHostOverride, lib.BaseURLOverride, dev = oldPingHost, oldBase, oldDev
		monitorCode, noStdoutPassthru, verbose = oldMonitor, oldNoStdout, oldVerbose
		captureErrors = oldCapture
		for k, v := range saved {
			viper.Set(k, v)
		}
	})

	lib.PingHostOverride = mock.Server.URL
	lib.BaseURLOverride = mock.Server.URL + "/api"
	dev = false
	monitorCode = captureTestMonitor
	noStdoutPassthru = false
	verbose = false
	captureErrors = false
	viper.Set(varApiKey, "")
	viper.Set(varPingApiKey, captureTestKey)
	viper.Set(varEnv, "")
	viper.Set(varHostname, "worker-7")
	viper.Set(varLog, "")
	viper.Set(varPingApiHost, "")
	return mock
}

func skipWithoutPosixShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("exec capture tests drive a POSIX shell; Windows runs commands through PowerShell")
	}
}

func runQuietly(t *testing.T, command string) int {
	t.Helper()
	var code int
	testutil.CaptureStdoutStderr(func() { code = RunCommand(command, true, true) })
	return code
}

func envelopes(t *testing.T, mock *testutil.MockAPI) [][]testutil.EnvelopeItem {
	t.Helper()
	var out [][]testutil.EnvelopeItem
	for _, req := range mock.AllRequests() {
		if req.Path != "/api/envelope" {
			continue
		}
		if req.Method != "POST" || req.Headers.Get("Content-Encoding") != "gzip" ||
			req.Headers.Get("Content-Type") != "application/x-sentry-envelope" {
			t.Fatalf("envelope request %s with headers %v", req.Method, req.Headers)
		}
		if got := req.Headers.Get("X-Sentry-Auth"); got != "Sentry sentry_key="+captureTestKey+", sentry_version=7, sentry_client="+userAgent {
			t.Fatalf("X-Sentry-Auth %q", got)
		}
		if req.Headers.Get("User-Agent") != userAgent {
			t.Fatalf("User-Agent %q", req.Headers.Get("User-Agent"))
		}
		body, err := testutil.Gunzip(req.Body)
		if err != nil {
			t.Fatalf("envelope body is not gzip: %v", err)
		}
		header, items, err := testutil.DecodeEnvelope(body)
		if err != nil {
			t.Fatal(err)
		}
		if sdk, _ := header["sdk"].(map[string]interface{}); sdk["name"] != "cronitor-cli" || sdk["version"] != Version {
			t.Fatalf("envelope sdk %v", header["sdk"])
		}
		out = append(out, items)
	}
	return out
}

func onlyEvent(t *testing.T, mock *testutil.MockAPI) decodedEvent {
	t.Helper()
	envs := envelopes(t, mock)
	if len(envs) != 1 || len(envs[0]) != 1 || envs[0][0].Header["type"] != "event" {
		t.Fatalf("want exactly one envelope with one event item, got %d envelopes", len(envs))
	}
	var ev decodedEvent
	if err := json.Unmarshal(envs[0][0].Payload, &ev); err != nil {
		t.Fatal(err)
	}
	if len(ev.Exception.Values) != 1 {
		t.Fatalf("want one exception value, got %+v", ev.Exception)
	}
	return ev
}

func runPingSeries(t *testing.T, mock *testutil.MockAPI) string {
	t.Helper()
	for _, req := range mock.AllRequests() {
		if strings.HasPrefix(req.Path, "/ping/") && req.QueryParams.Get("state") == "run" {
			return req.QueryParams.Get("series")
		}
	}
	t.Fatal("no run ping recorded")
	return ""
}

func TestCaptureErrorsPythonTraceback(t *testing.T) {
	skipWithoutPosixShell(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	mock := withCaptureTest(t)
	captureErrors = true
	viper.Set(varEnv, "staging")

	script := filepath.Join(t.TempDir(), "job.py")
	src := "def main():\n    raise ValueError(\"boom\")\n\nprint(\"starting\", flush=True)\nmain()\n"
	if err := os.WriteFile(script, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}

	if code := runQuietly(t, python+" "+script); code != 1 {
		t.Fatalf("exit code %d, want 1", code)
	}

	ev := onlyEvent(t, mock)
	exc := ev.Exception.Values[0]
	if exc.Type != "ValueError" || exc.Value != "boom" || ev.Platform != "python" || ev.Level != "error" {
		t.Errorf("event %s: %s platform=%s level=%s", exc.Type, exc.Value, ev.Platform, ev.Level)
	}
	if exc.Mechanism["type"] != "cronitor.exec" || exc.Mechanism["handled"] != false {
		t.Errorf("mechanism %v", exc.Mechanism)
	}
	if exc.Stacktrace == nil {
		t.Fatal("want a stacktrace parsed from the traceback")
	}
	want := []lib.Frame{
		{Filename: script, Function: "<module>", Lineno: 5, ContextLine: "main()", InApp: true},
		{Filename: script, Function: "main", Lineno: 2, ContextLine: `raise ValueError("boom")`, InApp: true},
	}
	if len(exc.Stacktrace.Frames) != len(want) {
		t.Fatalf("frames %+v", exc.Stacktrace.Frames)
	}
	for i := range want {
		if exc.Stacktrace.Frames[i] != want[i] {
			t.Errorf("frame %d = %+v, want %+v", i, exc.Stacktrace.Frames[i], want[i])
		}
	}

	if ev.Tags["cronitor.monitor"] != captureTestMonitor || ev.Tags["exit_code"] != "1" ||
		ev.Tags["cronitor.series"] != runPingSeries(t, mock) || ev.Tags["host"] != "worker-7" ||
		ev.Tags["command"] != filepath.Base(python) {
		t.Errorf("tags %v", ev.Tags)
	}
	if ev.ServerName != "worker-7" || ev.Environment != "staging" {
		t.Errorf("server_name %q environment %q", ev.ServerName, ev.Environment)
	}
	if ev.SDK["name"] != "cronitor-cli" || ev.SDK["version"] != Version {
		t.Errorf("sdk %v", ev.SDK)
	}
	tail, _ := ev.Extra["output_tail"].(string)
	if !strings.HasPrefix(tail, "starting\n") || !strings.Contains(tail, "ValueError: boom") {
		t.Errorf("output_tail %q", tail)
	}
	if _, err := time.Parse(time.RFC3339, ev.Timestamp); err != nil {
		t.Errorf("timestamp %q", ev.Timestamp)
	}
}

func TestCaptureErrorsShellFailureIsExitStatus(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)
	captureErrors = true

	code := runQuietly(t, "echo 'step 1 ok'; echo 'rsync: connection refused' >&2; echo; exit 3")
	if code != 3 {
		t.Fatalf("exit code %d, want 3", code)
	}

	ev := onlyEvent(t, mock)
	exc := ev.Exception.Values[0]
	if exc.Type != "ExitStatus" || exc.Value != "rsync: connection refused" || ev.Platform != "other" {
		t.Errorf("event %s: %q platform=%s", exc.Type, exc.Value, ev.Platform)
	}
	if exc.Stacktrace != nil {
		t.Errorf("shell failure must have no stacktrace, got %+v", exc.Stacktrace)
	}
	if ev.Tags["exit_code"] != "3" {
		t.Errorf("exit_code tag %q", ev.Tags["exit_code"])
	}
	if ev.Environment != "" {
		t.Errorf("environment must be omitted when unset, got %q", ev.Environment)
	}
}

func TestCaptureErrorsSilentFailureUsesExitStatusText(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)
	captureErrors = true

	if code := runQuietly(t, "exit 4"); code != 4 {
		t.Fatalf("exit code %d", code)
	}
	ev := onlyEvent(t, mock)
	if v := ev.Exception.Values[0]; v.Type != "ExitStatus" || v.Value != "exit status 4" {
		t.Errorf("event %s: %q", v.Type, v.Value)
	}
	if _, ok := ev.Extra["output_tail"]; ok {
		t.Errorf("no output means no output_tail, got %v", ev.Extra)
	}
}

func TestCaptureErrorsSuccessSendsNoEvent(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)
	captureErrors = true

	if code := runQuietly(t, "echo fine"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if n := len(envelopes(t, mock)); n != 0 {
		t.Errorf("a successful run must send no event, got %d envelopes", n)
	}
}

func TestCaptureErrorsNoStdoutSendsNoOutput(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)
	captureErrors, noStdoutPassthru = true, true

	code := runQuietly(t, "printf 'Traceback (most recent call last):\\n  File \"/app/a.py\", line 1, in <module>\\nSecretError: hunter2\\n'; exit 2")
	if code != 2 {
		t.Fatalf("exit code %d", code)
	}
	ev := onlyEvent(t, mock)
	if v := ev.Exception.Values[0]; v.Type != "ExitStatus" || v.Value != "exit status 2" {
		t.Errorf("with --no-stdout the event must not use output, got %s: %q", v.Type, v.Value)
	}
	if len(ev.Extra) != 0 {
		t.Errorf("with --no-stdout there must be no output_tail, got %v", ev.Extra)
	}
	if command, ok := ev.Tags["command"]; ok {
		t.Errorf("with --no-stdout there must be no command tag, got %q", command)
	}
}

// TestFailureEventCommandTag verifies that the command tag carries only the
// program basename and never leaks arguments or environment assignments.
func TestFailureEventCommandTag(t *testing.T) {
	withCaptureTest(t)

	cases := []struct {
		command string
		want    string
		omit    bool
	}{
		{"PGPASSWORD=hunter2 /usr/bin/psql -h db.internal -U admin --token=abc", "psql", false},
		{"FOO=1 BAR=s3cr3t mysql -pSECRET -e 'select 1'", "mysql", false},
		{"python3 /srv/app/job.py --api-key=supersecret", "python3", false},
		{"PGPASSWORD=x psql -h db", "psql", false},
		{`C:\secrets\app.exe --pw x`, "app.exe", false},
		{`"C:\Program Files\App\app.exe" --pw x`, "app.exe", false},
		{`"/opt/my app/run.sh" --token x`, "run.sh", false},
		{"ONLY_ENV=secret", "", true},
		{"unterminated 'quote --password=secret", "", true},
		{"FOO=1;mysql -pSUPERSECRET", "", true},
		{"FOO=1&&curl --token=SECRET", "", true},
		{"true;API_KEY=sk_live_123", "", true},
		{"/usr/bin/true&&SECRET=hunter2", "", true},
		{"--password=x", "", true},
		{`API_KEY=foo\ SUPERSECRET psql`, "", true},
	}
	for _, tc := range cases {
		ev := buildFailureEvent("", tc.command, "run-1", 1, nil, 1761706800)
		got, ok := ev.Tags["command"]
		for _, secret := range []string{"hunter2", "s3cr3t", "SECRET", "SUPERSECRET", "sk_live_123", "abc", "supersecret", "secrets"} {
			if strings.Contains(got, secret) {
				t.Errorf("command tag %q leaked secret %q", got, secret)
			}
		}
		if tc.omit {
			if ok {
				t.Errorf("command %q: expected omitted tag, got %q", tc.command, got)
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("command %q: tag = %q (present=%v), want %q", tc.command, got, ok, tc.want)
		}
	}

	noStdoutPassthru = true
	ev := buildFailureEvent("", "mysql -pSECRET -e 'select 1'", "run-1", 1, nil, 1761706800)
	if command, ok := ev.Tags["command"]; ok {
		t.Errorf("with --no-stdout there must be no command tag, got %q", command)
	}
	if ev.Tags["exit_code"] != "1" || ev.Tags["host"] != "worker-7" {
		t.Errorf("the other tags stay: %v", ev.Tags)
	}
}

func TestCaptureErrorsWithoutKeySendsNothing(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)
	captureErrors = true
	viper.Set(varPingApiKey, "")
	viper.Set(varApiKey, "")

	if code := runQuietly(t, "echo out; exit 5"); code != 5 {
		t.Fatalf("missing key must not change the exit code, got %d", code)
	}
	for _, req := range mock.AllRequests() {
		if req.Path == "/api/envelope" {
			t.Fatal("no envelope may be sent without an API key")
		}
	}
}

func TestCaptureErrorsFallsBackToApiKey(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)
	captureErrors = true
	viper.Set(varPingApiKey, "")
	viper.Set(varApiKey, "fullapikey")

	runQuietly(t, "exit 1")
	var auth string
	for _, req := range mock.AllRequests() {
		if req.Path == "/api/envelope" {
			auth = req.Headers.Get("X-Sentry-Auth")
		}
	}
	if !strings.HasPrefix(auth, "Sentry sentry_key=fullapikey,") {
		t.Errorf("want CRONITOR_API_KEY as the fallback key, got %q", auth)
	}
}

func TestCaptureFlagsOffSendNoEnvelope(t *testing.T) {
	skipWithoutPosixShell(t)
	mock := withCaptureTest(t)

	if code := runQuietly(t, "echo 'ERROR: something broke'; exit 2"); code != 2 {
		t.Fatalf("exit code %d", code)
	}
	var sawFail bool
	for _, req := range mock.AllRequests() {
		if req.Path == "/api/envelope" {
			t.Fatal("flags off must not send envelopes")
		}
		if strings.HasPrefix(req.Path, "/ping/") && req.QueryParams.Get("state") == "fail" {
			sawFail = true
		}
	}
	if !sawFail {
		t.Error("the fail ping must still be sent")
	}
}

func TestExecArgsAcceptCaptureFlagsInAnyOrder(t *testing.T) {
	oldArgs, oldParts, oldMonitor := os.Args, commandParts, monitorCode
	oldCapture, oldNoStdout := captureErrors, noStdoutPassthru
	t.Cleanup(func() {
		os.Args, commandParts, monitorCode = oldArgs, oldParts, oldMonitor
		captureErrors, noStdoutPassthru = oldCapture, oldNoStdout
	})

	// main.go inserts "--" after the first token following "exec", so a
	// second flag lands after it where cobra no longer parses flags.
	os.Args = []string{"cronitor", "exec", "--capture-errors", "--", "--no-stdout", "nightly-job", "python3", "job.py"}
	commandParts, monitorCode = nil, ""
	captureErrors, noStdoutPassthru = false, false

	if err := execCmd.Args(execCmd, nil); err != nil {
		t.Fatal(err)
	}
	if monitorCode != "nightly-job" || strings.Join(commandParts, " ") != "python3 job.py" {
		t.Errorf("monitor %q command %q", monitorCode, commandParts)
	}
	if !captureErrors || !noStdoutPassthru {
		t.Errorf("flags before the key must all apply: capture=%v no-stdout=%v", captureErrors, noStdoutPassthru)
	}

	// Flags after the key belong to the wrapped command.
	os.Args = []string{"cronitor", "exec", "nightly-job", "--", "grep", "--capture-errors", "x"}
	commandParts, monitorCode = nil, ""
	captureErrors, noStdoutPassthru = false, false
	if err := execCmd.Args(execCmd, nil); err != nil {
		t.Fatal(err)
	}
	if captureErrors || strings.Join(commandParts, " ") != "grep --capture-errors x" {
		t.Errorf("a flag after the key must stay in the command: capture=%v command %q", captureErrors, commandParts)
	}
}
