package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gump/cotask/server/internal/models"
	"github.com/spf13/cobra"
)

// taskArg returns the task that a files command works on: the flag, or the
// task of the turn that runs the command.
func taskArg(flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if id := os.Getenv("COTASK_TASK_ID"); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("name the task with --task <identifier|id>")
}

// newAttachCmd adds files to a task. An agent uses it for evidence that a
// person can look at: a screenshot, a recording, a report.
func newAttachCmd(st *appState) *cobra.Command {
	var task string
	cmd := &cobra.Command{
		Use:   "attach <file>...",
		Short: "Add files to a task (images, video, documents; 100 MB each)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			id, err := taskArg(task)
			if err != nil {
				return err
			}
			for _, path := range args {
				att, err := st.client.upload(cmd, id, path)
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "attached %s  %s  (%d bytes)\n", att.ID, att.Name, att.Size)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&task, "task", "", "the task (identifier or id); default: the task of the running turn")
	return cmd
}

// upload sends one file as multipart/form-data.
func (c *Client) upload(cmd *cobra.Command, task, path string) (*models.Attachment, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// The form goes through a pipe, so a large file is not held in memory.
	pr, pw := io.Pipe()
	form := multipart.NewWriter(pw)
	go func() {
		part, err := form.CreateFormFile("file", filepath.Base(path))
		if err == nil {
			_, err = io.Copy(part, f)
		}
		if err == nil {
			err = form.Close()
		}
		pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodPost, c.BaseURL+"/tasks/"+task+"/attachments", pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	c.authorize(req)
	// No client timeout: an upload can take minutes.
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = string(bytes.TrimSpace(data))
		}
		return nil, fmt.Errorf("%s (status %d)", e.Error, resp.StatusCode)
	}
	var att models.Attachment
	if err := json.Unmarshal(data, &att); err != nil {
		return nil, err
	}
	return &att, nil
}

// newFilesCmd lists and downloads the files of a task.
func newFilesCmd(st *appState) *cobra.Command {
	var task string
	cmd := &cobra.Command{
		Use:   "files",
		Short: "List the files of a task",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			id, err := taskArg(task)
			if err != nil {
				return err
			}
			t, err := resolveTask(cmd.Context(), st.client, id)
			if err != nil {
				return err
			}
			var list []models.Attachment
			if err := st.client.do(cmd.Context(), http.MethodGet, "/tasks/"+t.ID+"/attachments", nil, &list); err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no files")
				return nil
			}
			for _, a := range list {
				fmt.Fprintf(cmd.OutOrStdout(), "%s  %s  %s  %d bytes  by %s\n", a.ID, a.Name, a.ContentType, a.Size, a.CreatedBy)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&task, "task", "", "the task (identifier or id); default: the task of the running turn")

	var out string
	get := &cobra.Command{
		Use:   "get <file id>",
		Short: "Download a file of a task or of the channel of a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := st.requireToken(); err != nil {
				return err
			}
			req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, st.client.BaseURL+"/attachments/"+args[0]+"/content", nil)
			if err != nil {
				return err
			}
			// Go drops the header on the redirect to the storage, which
			// would refuse a second form of authorization.
			st.client.authorize(req)
			resp, err := (&http.Client{}).Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
				msg := string(bytes.TrimSpace(body))
				var env struct {
					Error string `json:"error"`
				}
				if json.Unmarshal(body, &env) == nil && env.Error != "" {
					msg = env.Error
				}
				return fmt.Errorf("download: %w", st.client.apiError(resp.StatusCode, msg))
			}
			path := out
			if path == "" {
				path = args[0]
				if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && params["filename"] != "" {
					path = filepath.Base(params["filename"])
				}
			}
			f, err := os.Create(path)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, resp.Body)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "saved %s  (%d bytes)\n", path, n)
			return nil
		},
	}
	get.Flags().StringVarP(&out, "output", "o", "", "where to save the file; default: its name, in the current directory")
	cmd.AddCommand(get)
	return cmd
}
