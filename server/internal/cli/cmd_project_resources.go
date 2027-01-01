package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gump/cotask/server/internal/models"
)

func newProjectResourcesCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "resources",
		Aliases: []string{"resource", "res"},
		Short:   "Manage project repositories and local directories",
	}
	cmd.AddCommand(
		newProjectResourcesListCmd(st),
		newProjectResourcesAddCmd(st),
		newProjectResourcesUpdateCmd(st),
		newProjectResourcesRemoveCmd(st),
	)
	return cmd
}

func newProjectResourcesListCmd(st *appState) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list <key|id>",
		Aliases: []string{"ls"},
		Short:   "List resources of a project",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveProjectID(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			var list []models.ProjectResource
			if err := st.client.do(cmd.Context(), http.MethodGet, "/projects/"+pid+"/resources", nil, &list); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(list)
			}
			if len(list) == 0 {
				fmt.Fprintln(out, "No project resources.")
				return nil
			}
			tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, header("ID\tKIND\tNAME\tTARGET\tBRANCH\tMODE\tPRIMARY\tSPARSE"))
			for _, r := range list {
				target := r.RepoURL
				if r.Kind == models.ResourceKindLocalDirectory {
					target = r.LocalPath
					if r.DaemonID != nil && *r.DaemonID != "" {
						target = *r.DaemonID + ":" + target
					}
				}
				primary := ""
				if r.IsPrimary {
					primary = "yes"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					r.ID,
					r.Kind,
					truncate(r.Name, 32),
					truncate(dashIfEmpty(target), 48),
					dashIfEmpty(r.BaseBranch),
					dashIfEmpty(r.ExecutionMode),
					dashIfEmpty(primary),
					dashIfEmpty(strings.Join(r.SparsePaths, ",")),
				)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newProjectResourcesAddCmd(st *appState) *cobra.Command {
	var kind, name, repo, branch, daemonID, localPath, mode string
	var sparse []string
	var primary bool
	var position int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "add <key|id>",
		Short: "Add a git repository or local directory resource to a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveProjectID(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			kind = strings.TrimSpace(kind)
			if !models.ValidResourceKind(kind) {
				return fmt.Errorf("--kind must be git_repo or local_directory")
			}
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("--name is required")
			}
			body := map[string]any{
				"kind": kind,
				"name": name,
			}
			if cmd.Flags().Changed("repo") {
				body["repoUrl"] = repo
			}
			if cmd.Flags().Changed("branch") {
				body["baseBranch"] = branch
			}
			if cmd.Flags().Changed("sparse") {
				body["sparsePaths"] = sparse
			}
			if cmd.Flags().Changed("daemon") {
				body["daemonId"] = daemonID
			}
			if cmd.Flags().Changed("path") {
				body["localPath"] = localPath
			}
			if cmd.Flags().Changed("mode") {
				body["executionMode"] = mode
			}
			if cmd.Flags().Changed("primary") {
				body["isPrimary"] = primary
			}
			if cmd.Flags().Changed("position") {
				body["position"] = position
			}

			var raw json.RawMessage
			if err := st.client.do(cmd.Context(), http.MethodPost, "/projects/"+pid+"/resources", body, &raw); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				_, err := fmt.Fprintln(out, string(raw))
				return err
			}
			var prop struct {
				Status   string `json:"status"`
				Proposal int64  `json:"proposal"`
				Message  string `json:"message"`
			}
			if json.Unmarshal(raw, &prop) == nil && prop.Status == "proposed" {
				fmt.Fprintf(out, "Proposed (proposal %d). %s\n", prop.Proposal, prop.Message)
				return nil
			}
			var res models.ProjectResource
			if err := json.Unmarshal(raw, &res); err != nil {
				return err
			}
			fmt.Fprintf(out, "Added %s resource %s (%s)\n", res.Kind, colorize(ansiBold, res.Name), res.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "resource kind: git_repo or local_directory (required)")
	cmd.Flags().StringVar(&name, "name", "", "display name of the resource (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "git repository URL or owner/name (for git_repo)")
	cmd.Flags().StringVar(&branch, "branch", "", "base branch (default: repository default branch)")
	cmd.Flags().StringSliceVar(&sparse, "sparse", nil, "cone sparse-checkout relative path (repeatable)")
	cmd.Flags().StringVar(&daemonID, "daemon", "", "daemon ID (for local_directory)")
	cmd.Flags().StringVar(&localPath, "path", "", "absolute local directory path (for local_directory)")
	cmd.Flags().StringVar(&mode, "mode", models.ExecutionModeWorktree, "execution mode: worktree or in_place")
	cmd.Flags().BoolVar(&primary, "primary", false, "mark this resource as primary in its scope")
	cmd.Flags().IntVar(&position, "position", 0, "ordering position")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newProjectResourcesUpdateCmd(st *appState) *cobra.Command {
	var name, repo, branch, daemonID, localPath, mode, primaryStr string
	var sparse []string
	var clearSparse, asJSON bool
	var position int

	cmd := &cobra.Command{
		Use:   "update <key|id> <resource-id>",
		Short: "Update a project resource",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveProjectID(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			rid := strings.TrimSpace(args[1])
			fl := cmd.Flags()
			body := map[string]any{}
			if fl.Changed("name") {
				body["name"] = name
			}
			if fl.Changed("repo") {
				body["repoUrl"] = repo
			}
			if fl.Changed("branch") {
				body["baseBranch"] = branch
			}
			if clearSparse {
				body["sparsePaths"] = []string{}
			} else if fl.Changed("sparse") {
				body["sparsePaths"] = sparse
			}
			if fl.Changed("daemon") {
				body["daemonId"] = daemonID
			}
			if fl.Changed("path") {
				body["localPath"] = localPath
			}
			if fl.Changed("mode") {
				body["executionMode"] = mode
			}
			if fl.Changed("primary") {
				b, err := strconv.ParseBool(primaryStr)
				if err != nil {
					return fmt.Errorf("--primary must be true or false")
				}
				body["isPrimary"] = b
			}
			if fl.Changed("position") {
				body["position"] = position
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to update: pass one or more resource flags")
			}

			var raw json.RawMessage
			if err := st.client.do(cmd.Context(), http.MethodPatch, "/projects/"+pid+"/resources/"+rid, body, &raw); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				_, err := fmt.Fprintln(out, string(raw))
				return err
			}
			var prop struct {
				Status   string `json:"status"`
				Proposal int64  `json:"proposal"`
				Message  string `json:"message"`
			}
			if json.Unmarshal(raw, &prop) == nil && prop.Status == "proposed" {
				fmt.Fprintf(out, "Proposed (proposal %d). %s\n", prop.Proposal, prop.Message)
				return nil
			}
			var res models.ProjectResource
			if err := json.Unmarshal(raw, &res); err != nil {
				return err
			}
			fmt.Fprintf(out, "Updated resource %s (%s)\n", colorize(ansiBold, res.Name), res.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new display name")
	cmd.Flags().StringVar(&repo, "repo", "", "new git repository URL or owner/name")
	cmd.Flags().StringVar(&branch, "branch", "", "new base branch")
	cmd.Flags().StringSliceVar(&sparse, "sparse", nil, "replace cone sparse-checkout relative paths")
	cmd.Flags().BoolVar(&clearSparse, "clear-sparse", false, "clear all sparse paths")
	cmd.Flags().StringVar(&daemonID, "daemon", "", "new daemon ID (local_directory only)")
	cmd.Flags().StringVar(&localPath, "path", "", "new local directory path (local_directory only)")
	cmd.Flags().StringVar(&mode, "mode", "", "execution mode: worktree or in_place")
	cmd.Flags().StringVar(&primaryStr, "primary", "", "true or false")
	cmd.Flags().IntVar(&position, "position", 0, "new ordering position")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newProjectResourcesRemoveCmd(st *appState) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "rm <key|id> <resource-id>",
		Aliases: []string{"delete", "remove"},
		Short:   "Remove a resource from a project",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			pid, err := resolveProjectID(cmd.Context(), st.client, args[0])
			if err != nil {
				return err
			}
			rid := strings.TrimSpace(args[1])
			return st.client.change(cmd.Context(), cmd.OutOrStdout(), http.MethodDelete, "/projects/"+pid+"/resources/"+rid, nil,
				"Removed resource "+rid+".")
		},
	}
	return cmd
}
