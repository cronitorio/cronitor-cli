package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cronitorio/cronitor-cli/lib"
	"github.com/kballard/go-shellquote"
	"github.com/spf13/viper"
)

// Error capture for `cronitor exec --capture-errors`.
// Sends Sentry-format envelopes to {ping host}/api/envelope. Nothing here
// may change the wrapped command's exit code or block its output.

var captureErrors bool

const (
	captureReadBytes = 256 * 1024 // read at most this much of the output to build an event
	captureTailLines = 100
	captureTailBytes = 16 * 1024
	maxTagValue      = 200
)

// ingestHost is the host pings go to, so envelopes follow
// CRONITOR_PING_API_HOST / --ping-api-host.
func ingestHost() string {
	if lib.PingHostOverride != "" {
		return lib.PingHostOverride
	}
	if dev {
		return "http://localhost:8000"
	}
	return normalizePingApiHost(viper.GetString(varPingApiHost))
}

// ingestApiKey is the ping API key, falling back to the API key, as for pings.
func ingestApiKey() string {
	if key := viper.GetString(varPingApiKey); key != "" {
		return key
	}
	return viper.GetString(varApiKey)
}

func sendEnvelope(env *lib.Envelope, apiKey string) error {
	return lib.SendEnvelope(ingestHost(), apiKey, userAgent, env)
}

// readOutputTail returns up to the last max bytes of the captured output,
// starting at a line boundary. It uses ReadAt so it does not disturb the
// file offset used by the log upload running alongside it.
func readOutputTail(tempFile *os.File, max int64) string {
	if tempFile == nil {
		return ""
	}
	size, err := getFileSize(tempFile)
	if err != nil || size == 0 {
		return ""
	}
	offset := int64(0)
	if size > max {
		offset = size - max
	}
	buf := make([]byte, size-offset)
	n, _ := tempFile.ReadAt(buf, offset)
	buf = buf[:n]
	if offset > 0 {
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	return string(buf)
}

// buildFailureEvent turns a failed run into an exception event: the last
// Python or Node traceback in the output when there is one, otherwise
// ExitStatus with the last non-empty output line. The command tag carries
// only the program basename (omitted with --no-stdout).
func buildFailureEvent(output, command, series string, exitCode int, runErr error, endTime float64) *lib.Event {
	var ev *lib.Event
	if parsed, ok := lib.ParseTraceback(output); ok {
		ev = lib.NewExceptionEvent(parsed.Type, parsed.Value, parsed.Platform, parsed.Frames, Version)
	} else {
		value := lastNonEmptyLine(output)
		if value == "" && runErr != nil {
			value = runErr.Error()
		}
		if value == "" {
			value = fmt.Sprintf("exit status %d", exitCode)
		}
		ev = lib.NewExceptionEvent("ExitStatus", value, "other", nil, Version)
	}

	host := effectiveHostname()
	sec := int64(endTime)
	ev.Timestamp = lib.FormatIngestTime(time.Unix(sec, int64((endTime-float64(sec))*1e9)))
	ev.ServerName = host
	ev.Environment = viper.GetString(varEnv)
	ev.Tags = map[string]string{
		"cronitor.monitor": monitorCode,
		"cronitor.series":  series,
		"exit_code":        strconv.Itoa(exitCode),
		"host":             lib.TruncateChars(host, maxTagValue),
	}
	if !noStdoutPassthru {
		if prog := commandProgramName(command); prog != "" {
			ev.Tags["command"] = prog
		}
	}
	if tail := outputTail(output); tail != "" {
		ev.Extra = map[string]interface{}{"output_tail": tail}
	}
	return ev
}

// commandProgramName returns the basename of the first token of command
// that is not a NAME=value environment assignment, or "" if command cannot
// be split or has no such token.
func commandProgramName(command string) string {
	tokens, err := shellquote.Split(command)
	if err != nil {
		return ""
	}
	for _, tok := range tokens {
		if tok == "" || isEnvAssignment(tok) {
			continue
		}
		base := filepath.Base(tok)
		if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
			return ""
		}
		return lib.TruncateChars(base, maxTagValue)
	}
	return ""
}

func isEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if i > 0 && !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func outputTail(output string) string {
	output = strings.TrimRight(output, "\r\n")
	if output == "" {
		return ""
	}
	lines := strings.Split(output, "\n")
	if len(lines) > captureTailLines {
		lines = lines[len(lines)-captureTailLines:]
	}
	return lib.TailBytes(strings.Join(lines, "\n"), captureTailBytes)
}

func lastNonEmptyLine(output string) string {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

func sendFailureEvent(ev *lib.Event, apiKey string, wg *sync.WaitGroup) {
	defer wg.Done()
	env, err := lib.NewEventEnvelope(ev)
	if err != nil {
		log(err.Error())
		return
	}
	log(fmt.Sprintf("Sending exception event %s to %s/api/envelope", ev.EventID, ingestHost()))
	if err := sendEnvelope(env, apiKey); err != nil {
		log(err.Error())
	}
}
