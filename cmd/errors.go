package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cronitorio/cronitor-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var errorsCmd = &cobra.Command{
	Use:     "errors",
	Aliases: []string{"error"},
	Short:   "Read Error Apps, error groups, and error events",
	Long: `Read Error Apps, error groups, and error events received from
the Cronitor SDKs or any Sentry SDK configured with an Error App ingest key.

Error groups aggregate matching exceptions and capture_message events by
fingerprint and are identified by an opaque key (err_<16 hex>). Error Apps
are identified by app_<16 hex>.

Read commands need an API key with the errors:read scope. Deleting an
Error App needs errors:write.

Examples:
  cronitor errors apps
  cronitor errors apps delete app_0123456789abcdef
  cronitor errors list
  cronitor errors list --app app_0123456789abcdef --since 24h
  cronitor errors list --status open --level error --order-by -event_count
  cronitor errors get err_0123456789abcdef
  cronitor errors events err_0123456789abcdef
  cronitor errors events err_0123456789abcdef <event_id>`,
	Run: func(cmd *cobra.Command, args []string) {
		cmd.Help()
	},
}

var (
	errorsJSON   bool
	errorsFormat string
	// list, events, and apps filters
	errorsApp           string
	errorsEnv           string
	errorsStatus        string
	errorsLevel         string
	errorsSince         string
	errorsStart         string
	errorsEnd           string
	errorsSearch        string
	errorsOrderBy       string
	errorsPage          int
	errorsPageSize      int
	errorsCursor        string
	errorsLimit         int
	errorsAppsDeleteYes bool
)

func resetErrorsFlags() {
	errorsJSON = false
	errorsFormat = ""
	errorsApp = ""
	errorsEnv = ""
	errorsStatus = ""
	errorsLevel = ""
	errorsSince = ""
	errorsStart = ""
	errorsEnd = ""
	errorsSearch = ""
	errorsOrderBy = ""
	errorsPage = 1
	errorsPageSize = 0
	errorsCursor = ""
	errorsLimit = 0
	errorsAppsDeleteYes = false
}

func init() {
	RootCmd.AddCommand(errorsCmd)
	errorsCmd.PersistentPreRunE = readCommandPreRun(&errorsFormat)
	errorsCmd.PersistentFlags().BoolVar(&errorsJSON, "json", false, "Print the API response as JSON")
	errorsCmd.PersistentFlags().StringVar(&errorsFormat, "format", "", "Output format: json, table (--format json is the same as --json)")
}

// --- LIST ---
var errorsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List error groups",
	Long: `List error groups, most recently seen first.

--app filters by Error App key (app_<16 hex>). --env filters by environment
key or name. --status filters by open, resolved, or ignored. --since takes a
duration (30m, 24h, 7d, 2w) and sends start=now minus that duration. --start
and --end take unix seconds or an ISO 8601 time.

Examples:
  cronitor errors list
  cronitor errors list --env production --since 7d
  cronitor errors list --app app_0123456789abcdef --status open
  cronitor errors list --level fatal --order-by -event_count
  cronitor errors list -q JSONDecodeError --order-by -event_count
  cronitor errors list --page 2 --page-size 100
  cronitor errors list --json`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		start, err := readAPIStart(errorsSince, errorsStart)
		if err != nil {
			failAndExit(err.Error())
			return
		}
		app, err := optionalErrorAppArg(errorsApp)
		if err != nil {
			failAndExit(err.Error())
			return
		}
		q := lib.ErrorGroupQuery{
			App:      app,
			Env:      errorsEnv,
			Status:   errorsStatus,
			Level:    errorsLevel,
			Start:    start,
			End:      errorsEnd,
			Search:   errorsSearch,
			OrderBy:  errorsOrderBy,
			Page:     errorsPage,
			PageSize: errorsPageSize,
		}

		client := lib.NewAPIClient(dev, errorsLog)
		resp, err := client.GET(lib.ErrorGroupsPath, q.Params())
		if err != nil {
			failAndExit(fmt.Sprintf("Failed to list error groups: %s", err))
			return
		}
		if !resp.IsSuccess() {
			failReadAPI(resp)
			return
		}
		if readJSONOutput(errorsJSON, errorsFormat) {
			fmt.Println(FormatJSON(lib.StripControlJSON(resp.Body)))
			return
		}

		var page lib.ErrorGroupPage
		if err := decodeForDisplay(resp.Body, &page); err != nil {
			failAndExit(fmt.Sprintf("Failed to parse response: %s", err))
			return
		}
		fmt.Println(renderErrorGroupTable(page, nowFn()))
	},
}

func init() {
	errorsCmd.AddCommand(errorsListCmd)
	resetErrorsFlags()

	f := errorsListCmd.Flags()
	f.StringVar(&errorsApp, "app", "", "Filter by Error App key (app_<16 hex>)")
	f.StringVar(&errorsEnv, "env", "", "Filter by environment key or name")
	f.StringVar(&errorsStatus, "status", "", "Filter by status: open, resolved, ignored")
	f.StringVar(&errorsLevel, "level", "", "Filter by level: fatal, error, warning, info, debug")
	f.StringVar(&errorsSince, "since", "", "Only groups seen in this long: 30m, 24h, 7d, 2w (sets start)")
	f.StringVar(&errorsStart, "start", "", "Range start: unix seconds or ISO 8601")
	f.StringVar(&errorsEnd, "end", "", "Range end: unix seconds or ISO 8601")
	f.StringVarP(&errorsSearch, "search", "q", "", "Search title, culprit, type, or key")
	f.StringVar(&errorsOrderBy, "order-by", "", "Sort: -last_seen (default), last_seen, -first_seen, first_seen, -event_count, event_count")
	f.IntVar(&errorsPage, "page", 1, "Page number")
	f.IntVar(&errorsPageSize, "page-size", 0, "Groups per page (default 50, max 200)")
}

func renderErrorGroupTable(page lib.ErrorGroupPage, now time.Time) string {
	if len(page.Data) == 0 {
		return mutedStyle.Render("No error groups found")
	}
	table := &UITable{
		Headers: []string{"KEY", "APP", "STATUS", "LEVEL", "EVENTS", "LAST SEEN", "TITLE"},
	}
	for _, g := range page.Data {
		table.Rows = append(table.Rows, []string{
			g.Key,
			dashIfEmpty(appDisplayName(g.App)),
			groupStatusSummary(g.Environments),
			styleLevel(g.Level, g.Level),
			fmt.Sprintf("%d", g.EventCount),
			relativeTime(g.LastSeen, now),
			truncateRunes(g.Title, 40),
		})
	}
	output := table.Render()
	if page.TotalCount > 0 {
		output += "\n" + mutedStyle.Render(fmt.Sprintf("Showing page %d of %d • %d error groups total",
			page.Page, page.PageCount, page.TotalCount))
	}
	return output
}

// --- GET ---
var errorsGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Show an error group and its latest event",
	Long: `Show an error group: metadata, per-environment statuses, its hourly counts
for the last 24 hours, and the latest event with its stack trace (oldest
frame first, library frames marked [lib]) or message details.

<key> is the error group key (err_<16 hex>).

Examples:
  cronitor errors get err_0123456789abcdef
  cronitor errors get err_0123456789abcdef --json`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		key := errorGroupArg(args[0])
		client := lib.NewAPIClient(dev, errorsLog)
		resp, err := client.GET(lib.ErrorGroupPath(key), nil)
		if err != nil {
			failAndExit(fmt.Sprintf("Failed to get error group: %s", err))
			return
		}
		if !resp.IsSuccess() {
			failReadAPI(resp)
			return
		}
		if readJSONOutput(errorsJSON, errorsFormat) {
			fmt.Println(FormatJSON(lib.StripControlJSON(resp.Body)))
			return
		}
		var detail lib.ErrorGroupDetail
		if err := decodeForDisplay(resp.Body, &detail); err != nil {
			failAndExit(fmt.Sprintf("Failed to parse response: %s", err))
			return
		}
		fmt.Print(renderErrorGroupDetail(detail, nowFn()))
	},
}

// --- EVENTS ---
var errorsEventsCmd = &cobra.Command{
	Use:   "events <key> [event_id]",
	Short: "List a group's events, or show one event",
	Long: `Without an event id, list the events in an error group, newest first. When
there are more, the footer prints a cursor to pass to --cursor. --env filters
by environment key or name, and --app filters by Error App key.

With an event id, show that event with its stack trace or message, breadcrumb
count, tags, and extra data.

Examples:
  cronitor errors events err_0123456789abcdef
  cronitor errors events err_0123456789abcdef --env production --limit 20
  cronitor errors events err_0123456789abcdef --cursor 1761693005000001:7ed21b04c0dcde1c638e5c8480ad0026
  cronitor errors events err_0123456789abcdef <event_id>
  cronitor errors events err_0123456789abcdef <event_id> --json`,
	Args: cobra.RangeArgs(1, 2),
	Run: func(cmd *cobra.Command, args []string) {
		key := errorGroupArg(args[0])
		client := lib.NewAPIClient(dev, errorsLog)

		if len(args) == 2 {
			eventID, err := lib.NormalizeErrorEventID(args[1])
			if err != nil {
				failAndExit(err.Error())
				return
			}
			resp, err := client.GET(lib.ErrorEventPath(key, eventID), nil)
			if err != nil {
				failAndExit(fmt.Sprintf("Failed to get error event: %s", err))
				return
			}
			if !resp.IsSuccess() {
				failReadAPI(resp)
				return
			}
			if readJSONOutput(errorsJSON, errorsFormat) {
				fmt.Println(FormatJSON(lib.StripControlJSON(resp.Body)))
				return
			}
			var ev lib.ErrorEvent
			if err := decodeForDisplay(resp.Body, &ev); err != nil {
				failAndExit(fmt.Sprintf("Failed to parse response: %s", err))
				return
			}
			fmt.Print(renderErrorEventDetail(ev, nowFn()))
			return
		}

		app, err := optionalErrorAppArg(errorsApp)
		if err != nil {
			failAndExit(err.Error())
			return
		}
		q := lib.ErrorEventQuery{
			Env:    errorsEnv,
			App:    app,
			Cursor: errorsCursor,
			Limit:  errorsLimit,
		}
		resp, err := client.GET(lib.ErrorEventsPath(key), q.Params())
		if err != nil {
			failAndExit(fmt.Sprintf("Failed to list error events: %s", err))
			return
		}
		if !resp.IsSuccess() {
			failReadAPI(resp)
			return
		}
		if readJSONOutput(errorsJSON, errorsFormat) {
			fmt.Println(FormatJSON(lib.StripControlJSON(resp.Body)))
			return
		}
		var page lib.ErrorEventPage
		if err := decodeForDisplay(resp.Body, &page); err != nil {
			failAndExit(fmt.Sprintf("Failed to parse response: %s", err))
			return
		}
		fmt.Println(renderErrorEventTable(page))
	},
}

// --- APPS ---
var errorsAppsCmd = &cobra.Command{
	Use:   "apps",
	Short: "List Error Apps",
	Long: `List Error Apps configured for your organization.

Ingest keys are omitted from the table; pass --json (or --format json) to
print them with ingest_url. API keys without the errors:write scope receive
masked ingest keys.

Examples:
  cronitor errors apps
  cronitor errors apps --page 2 --page-size 50
  cronitor errors apps --json`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		q := lib.ErrorAppQuery{
			Page:     errorsPage,
			PageSize: errorsPageSize,
		}
		client := lib.NewAPIClient(dev, errorsLog)
		resp, err := client.GET(lib.ErrorAppsPath, q.Params())
		if err != nil {
			failAndExit(fmt.Sprintf("Failed to list error apps: %s", err))
			return
		}
		if !resp.IsSuccess() {
			failReadAPI(resp)
			return
		}
		if readJSONOutput(errorsJSON, errorsFormat) {
			fmt.Println(FormatJSON(lib.StripControlJSON(resp.Body)))
			return
		}
		var page lib.ErrorAppPage
		if err := decodeForDisplay(resp.Body, &page); err != nil {
			failAndExit(fmt.Sprintf("Failed to parse response: %s", err))
			return
		}
		fmt.Println(renderErrorAppTable(page))
	},
}

func renderErrorAppTable(page lib.ErrorAppPage) string {
	if len(page.Data) == 0 {
		return mutedStyle.Render("No error apps found")
	}
	table := &UITable{
		Headers: []string{"KEY", "NAME", "CREATED", "UPDATED"},
	}
	for _, app := range page.Data {
		table.Rows = append(table.Rows, []string{
			app.Key,
			dashIfEmpty(app.Name),
			displayStamp(app.Created),
			displayStamp(app.Updated),
		})
	}
	output := table.Render()
	if page.TotalCount > 0 {
		output += "\n" + mutedStyle.Render(fmt.Sprintf("Showing page %d of %d • %d error apps total",
			page.Page, page.PageCount, page.TotalCount))
	}
	return output
}

func init() {
	errorsCmd.AddCommand(errorsGetCmd)
	errorsCmd.AddCommand(errorsEventsCmd)
	errorsCmd.AddCommand(errorsAppsCmd)

	ef := errorsEventsCmd.Flags()
	ef.StringVar(&errorsEnv, "env", "", "Filter by environment key or name")
	ef.StringVar(&errorsApp, "app", "", "Filter by Error App key (app_<16 hex>)")
	ef.StringVar(&errorsCursor, "cursor", "", "Pagination cursor from next_cursor")
	ef.IntVar(&errorsLimit, "limit", 0, "Events to return (default 50, max 200)")

	af := errorsAppsCmd.Flags()
	af.IntVar(&errorsPage, "page", 1, "Page number")
	af.IntVar(&errorsPageSize, "page-size", 0, "Apps per page (default 50, max 200)")

	errorsAppsCmd.AddCommand(errorsAppsDeleteCmd)
	errorsAppsDeleteCmd.Flags().BoolVarP(&errorsAppsDeleteYes, "yes", "y", false, "Delete without prompting")
}

// --- APPS DELETE ---
var errorsAppsDeleteCmd = &cobra.Command{
	Use:   "delete <app_key>",
	Short: "Delete an Error App",
	Long: `Delete an Error App, its error groups, and its stored error events.
This cannot be undone. Alerts watching only this app are deleted too.

Asks for confirmation unless --yes is set. Needs an API key with the
errors:write scope.

Examples:
  cronitor errors apps delete app_0123456789abcdef
  cronitor errors apps delete app_0123456789abcdef --yes`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		key, err := lib.NormalizeErrorAppID(args[0])
		if err != nil {
			failAndExit(err.Error())
			return
		}
		prompt := fmt.Sprintf("Deleting Error App %s also deletes its error events, and alerts watching only this app. This cannot be undone.\nDelete Error App %s?", key, key)
		if err := confirmAccountChange(prompt, errorsAppsDeleteYes); err != nil {
			failAndExit(fmt.Sprintf("Error app '%s' not deleted: %s", key, err))
			return
		}

		client := lib.NewAPIClient(dev, errorsLog)
		resp, err := client.DELETE(lib.ErrorAppPath(key), nil, nil)
		if err != nil {
			failAndExit(fmt.Sprintf("Failed to delete error app: %s", err))
			return
		}
		if resp.IsSuccess() {
			fmt.Printf("Error app '%s' deleted\n", key)
			return
		}
		failDeleteErrorApp(resp)
	},
}

// errorGroupArg validates an error group key argument and exits if invalid.
func errorGroupArg(arg string) string {
	key, err := lib.NormalizeErrorGroupID(arg)
	if err != nil {
		failAndExit(err.Error())
		return ""
	}
	return key
}

// optionalErrorAppArg validates and normalizes a non-empty --app filter value.
func optionalErrorAppArg(app string) (string, error) {
	if app == "" {
		return "", nil
	}
	return lib.NormalizeErrorAppID(app)
}

// readCommandPreRun checks for an API key and a valid --format before any
// errors subcommand runs.
func readCommandPreRun(format *string) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if cmd == errorsCmd {
			return nil
		}
		if len(viper.GetString(varApiKey)) < 10 {
			return errors.New("API key required. Run 'cronitor configure' or use --api-key flag")
		}
		return validateOutputFormat(*format)
	}
}

func readJSONOutput(jsonFlag bool, format string) bool {
	return jsonFlag || format == "json"
}

// readAPIStart returns the start= value: now minus --since, or --start.
func readAPIStart(since, start string) (string, error) {
	if since == "" {
		return start, nil
	}
	if start != "" {
		return "", errors.New("use --since or --start, not both")
	}
	s, err := lib.LookbackStart(since, nowFn())
	if err != nil {
		return "", fmt.Errorf("invalid --since: %s", err)
	}
	return s, nil
}

// decodeForDisplay decodes a read API response to print, with terminal
// controls stripped from every string in it, the event payload included.
func decodeForDisplay(body []byte, v interface{}) error {
	return json.Unmarshal(lib.StripControlJSON(body), v)
}

func failReadAPI(resp *lib.APIResponse) {
	msg := fmt.Sprintf("API Error (%d): %s", resp.StatusCode, resp.ParseError())
	if resp.StatusCode == 403 {
		msg += " (errors commands need an API key with the errors:read scope)"
	}
	failAndExit(msg)
}

func failDeleteErrorApp(resp *lib.APIResponse) {
	apiErr := resp.ParseError()
	if resp.StatusCode == 404 && apiErr == "" {
		apiErr = "Error app not found"
	}
	msg := fmt.Sprintf("API Error (%d): %s", resp.StatusCode, apiErr)
	if resp.StatusCode == 403 {
		msg += " (deleting an error app needs an API key with the errors:write scope)"
	}
	failAndExit(msg)
}

func styleLevel(level, text string) string {
	switch strings.ToLower(level) {
	case "fatal", "error", "critical":
		return errorStyle.Render(text)
	case "warning", "warn":
		return warningStyle.Render(text)
	case "debug", "trace":
		return mutedStyle.Render(text)
	}
	return text
}

func appDisplayName(app lib.ResourceRef) string {
	if app.Name != "" {
		return app.Name
	}
	return app.Key
}

func groupStatusSummary(envs []lib.ErrorGroupEnvironment) string {
	if len(envs) == 0 {
		return "-"
	}
	first := envs[0].Status
	allSame := true
	for _, e := range envs[1:] {
		if e.Status != first {
			allSame = false
			break
		}
	}
	if allSame {
		return first
	}
	parts := make([]string, 0, len(envs))
	for _, e := range envs {
		parts = append(parts, e.Key+":"+e.Status)
	}
	return strings.Join(parts, ", ")
}

// truncateRunes shortens s to at most n characters, ending with "…".
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n-1]) + "…"
}

// parseAPITime parses a read API timestamp (ISO 8601 UTC).
func parseAPITime(stamp string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999", "2006-01-02 15:04:05.999999Z07:00"} {
		if t, err := time.Parse(layout, stamp); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// displayStamp prints a timestamp to the second, in UTC.
func displayStamp(stamp string) string {
	if t, ok := parseAPITime(stamp); ok {
		return t.UTC().Format("2006-01-02T15:04:05Z")
	}
	return stamp
}

// relativeTime prints how long before now a timestamp was, like "3m ago".
func relativeTime(stamp string, now time.Time) string {
	t, ok := parseAPITime(stamp)
	if !ok {
		return stamp
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		if d < time.Second {
			return "just now"
		}
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}

// errorsLog strips terminal control sequences from verbose output before log
// re-encodes the body: json.Marshal writes C1 controls from event content raw.
func errorsLog(msg string) {
	if idx := strings.Index(msg, "{"); idx >= 0 {
		msg = msg[:idx] + string(lib.StripControlJSON([]byte(msg[idx:])))
	}
	log(lib.StripControlMultiline(msg))
}
