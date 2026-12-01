package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/cronitorio/cronitor-cli/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var issueEventsCmd = &cobra.Command{
	Use:   "issue-events",
	Short: "Manage the org-level issue event webhook",
	Long: `Manage the organization-level issue event webhook.

Cronitor POSTs JSON for issue.opened, issue.reopened, issue.alerted, issue.recovered and issue.resolved to one URL per organization, independent of notification lists.

Examples:
  cronitor issue-events list
  cronitor issue-events list --format json
  cronitor issue-events subscribe https://example.com/webhooks/cronitor
  cronitor issue-events subscribe https://example.com/webhooks/cronitor --format json
  cronitor issue-events unsubscribe`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(viper.GetString(varApiKey)) < 10 {
			return errors.New("API key required. Run 'cronitor configure' or use --api-key flag")
		}
		return nil
	},
	Run: func(cmd *cobra.Command, args []string) {
		cmd.Help()
	},
}

var (
	issueEventsFormat string
	issueEventsOutput string
)

func init() {
	RootCmd.AddCommand(issueEventsCmd)
	issueEventsCmd.PersistentFlags().StringVar(&issueEventsFormat, "format", "", "Output format: json, table")
	issueEventsCmd.PersistentFlags().StringVarP(&issueEventsOutput, "output", "o", "", "Write output to file")
}

var issueEventsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the issue event webhook subscription",
	Long: `List the organization-level issue event webhook subscription.

Examples:
  cronitor issue-events list
  cronitor issue-events list --format json`,
	Run: func(cmd *cobra.Command, args []string) {
		client := lib.NewAPIClient(dev, log)

		resp, err := client.GET("/issue-events", nil)
		if err != nil {
			Error(fmt.Sprintf("Failed to list issue event subscriptions: %s", err))
			os.Exit(1)
		}

		if !resp.IsSuccess() {
			Error(fmt.Sprintf("API Error (%d): %s", resp.StatusCode, resp.ParseError()))
			os.Exit(1)
		}

		var result struct {
			Subscriptions []struct {
				URL     string `json:"url"`
				Created string `json:"created"`
			} `json:"subscriptions"`
		}
		if err := json.Unmarshal(resp.Body, &result); err != nil {
			Error(fmt.Sprintf("Failed to parse response: %s", err))
			os.Exit(1)
		}

		format := issueEventsFormat
		if format == "" {
			format = "table"
		}

		if format == "json" {
			issueEventsOutputToTarget(FormatJSON(resp.Body))
			return
		}

		if len(result.Subscriptions) == 0 {
			issueEventsOutputToTarget("No issue event subscription")
			return
		}

		table := &UITable{
			Headers: []string{"URL", "CREATED"},
		}
		for _, s := range result.Subscriptions {
			table.Rows = append(table.Rows, []string{s.URL, s.Created})
		}

		issueEventsOutputToTarget(table.Render())
	},
}

var issueEventsSubscribeCmd = &cobra.Command{
	Use:   "subscribe <url>",
	Short: "Subscribe a webhook URL to issue events",
	Long: `Subscribe a webhook URL to receive organization-level issue event POSTs.

Replaces any existing subscription URL and rotates the signing secret.

Examples:
  cronitor issue-events subscribe https://example.com/webhooks/cronitor
  cronitor issue-events subscribe https://example.com/webhooks/cronitor --format json`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := json.Marshal(map[string]string{"url": args[0]})
		if err != nil {
			Error(fmt.Sprintf("Failed to encode request: %s", err))
			os.Exit(1)
		}

		client := lib.NewAPIClient(dev, log)
		resp, err := client.POST("/issue-events", body, nil)
		if err != nil {
			Error(fmt.Sprintf("Failed to subscribe issue event webhook: %s", err))
			os.Exit(1)
		}

		if !resp.IsSuccess() {
			Error(fmt.Sprintf("API Error (%d): %s", resp.StatusCode, resp.ParseError()))
			os.Exit(1)
		}

		if issueEventsFormat == "json" {
			issueEventsOutputToTarget(FormatJSON(resp.Body))
			return
		}

		var result struct {
			URL     string `json:"url"`
			Created string `json:"created"`
			Secret  string `json:"secret"`
		}
		if err := json.Unmarshal(resp.Body, &result); err != nil {
			Error(fmt.Sprintf("Failed to parse response: %s", err))
			os.Exit(1)
		}

		out := fmt.Sprintf(
			"URL: %s\nSecret: %s\nThis signing secret is shown only now; each POST carries X-Cronitor-Signature: sha256=<hex HMAC-SHA256 of the raw body> and X-Cronitor-Event.",
			result.URL,
			result.Secret,
		)
		issueEventsOutputToTarget(out)
	},
}

var issueEventsUnsubscribeCmd = &cobra.Command{
	Use:   "unsubscribe",
	Short: "Remove the issue event webhook subscription",
	Long: `Remove the organization-level issue event webhook subscription.

Examples:
  cronitor issue-events unsubscribe`,
	Run: func(cmd *cobra.Command, args []string) {
		client := lib.NewAPIClient(dev, log)

		resp, err := client.DELETE("/issue-events", nil, nil)
		if err != nil {
			Error(fmt.Sprintf("Failed to unsubscribe issue event webhook: %s", err))
			os.Exit(1)
		}

		if resp.IsSuccess() {
			Success("Issue event webhook unsubscribed")
		} else {
			Error(fmt.Sprintf("API Error (%d): %s", resp.StatusCode, resp.ParseError()))
			os.Exit(1)
		}
	},
}

func init() {
	issueEventsCmd.AddCommand(issueEventsListCmd)
	issueEventsCmd.AddCommand(issueEventsSubscribeCmd)
	issueEventsCmd.AddCommand(issueEventsUnsubscribeCmd)
}

func issueEventsOutputToTarget(content string) {
	if issueEventsOutput != "" {
		if err := os.WriteFile(issueEventsOutput, []byte(content+"\n"), 0600); err != nil {
			Error(fmt.Sprintf("Failed to write to %s: %s", issueEventsOutput, err))
			os.Exit(1)
		}
		Info(fmt.Sprintf("Output written to %s", issueEventsOutput))
	} else {
		fmt.Println(content)
	}
}
