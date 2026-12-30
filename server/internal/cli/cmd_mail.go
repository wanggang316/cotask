package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

func newMailCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mail",
		Short: "Send and reply to typed cross-bot and multi-role mail",
	}
	cmd.AddCommand(newMailSendCmd(st), newMailReplyCmd(st), newMailInboxCmd(st))
	return cmd
}

func newMailSendCmd(st *appState) *cobra.Command {
	var kind, toProject, toChat, toTask, subject, body string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "send",
		Short: "Send handoff, question, or passive status mail",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			reqBody := map[string]any{
				"kind":    kind,
				"subject": subject,
				"body":    body,
			}
			if toProject != "" {
				reqBody["toProjectId"] = toProject
			}
			if toChat != "" {
				reqBody["toChatId"] = toChat
			}
			if toTask != "" {
				reqBody["toTaskId"] = toTask
			}
			var mail models.AgentMail
			if err := st.client.do(cmd.Context(), http.MethodPost, "/mail", reqBody, &mail); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(mail)
			}
			fmt.Fprintf(out, "Sent %s mail %s\n", mail.Kind, mail.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "question", "mail kind: handoff, question, or status")
	cmd.Flags().StringVar(&toProject, "to-project", "", "target project key or id")
	cmd.Flags().StringVar(&toChat, "to-chat", "", "optional target chat id or 'new' to open a topic chat")
	cmd.Flags().StringVar(&toTask, "to-task", "", "target task id or identifier (required for status)")
	cmd.Flags().StringVar(&subject, "subject", "", "short subject")
	cmd.Flags().StringVar(&body, "body", "", "mail body (required)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	_ = cmd.MarkFlagRequired("body")
	return cmd
}

func newMailReplyCmd(st *appState) *cobra.Command {
	var body string
	cmd := &cobra.Command{
		Use:   "reply <mail-id>",
		Short: "Reply to an inbound question or handoff mail (repeatable)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			var mail models.AgentMail
			if err := st.client.do(cmd.Context(), http.MethodPost, "/mail/"+args[0]+"/reply", map[string]any{"body": body}, &mail); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Replied to mail %s (%d replies)\n", mail.ID, len(mail.Replies))
			return nil
		},
	}
	cmd.Flags().StringVar(&body, "body", "", "reply text (required)")
	_ = cmd.MarkFlagRequired("body")
	return cmd
}

func newMailInboxCmd(st *appState) *cobra.Command {
	var project, taskRef, kind, status string
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "inbox",
		Aliases: []string{"list", "ls"},
		Short:   "List cross-bot and multi-role mail",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			q := url.Values{}
			if project != "" {
				pid, err := resolveProjectID(cmd.Context(), st.client, project)
				if err != nil {
					return err
				}
				q.Set("projectId", pid)
			}
			if taskRef != "" {
				q.Set("taskId", taskRef)
			}
			if kind != "" {
				q.Set("kind", kind)
			}
			if status != "" {
				q.Set("status", status)
			}
			path := "/mail"
			if len(q) > 0 {
				path += "?" + q.Encode()
			}
			var list []models.AgentMail
			if err := st.client.do(cmd.Context(), http.MethodGet, path, nil, &list); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(list)
			}
			if len(list) == 0 {
				fmt.Fprintln(out, "No mail.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tKIND\tSTATUS\tFROM\tSUBJECT")
			for _, m := range list {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", m.ID, m.Kind, m.Status, m.FromRole, m.Subject)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "filter by project key or id")
	cmd.Flags().StringVar(&taskRef, "task", "", "filter by task id")
	cmd.Flags().StringVar(&kind, "kind", "", "filter by kind: handoff, question, status")
	cmd.Flags().StringVar(&status, "status", "", "filter by status: open, replied, closed")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}
