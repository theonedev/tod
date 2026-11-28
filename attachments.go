package main

import (
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"

	"github.com/spf13/cobra"
)

func addAttachmentFlag(commands ...*cobra.Command) {
	for _, cmd := range commands {
		cmd.Flags().StringArray("attach", nil, "Upload a local file (repeatable). Place it with [label](attachment:path) or ![alt](attachment:path). Unreferenced files are appended.")
	}
}

func postDescription(cmd *cobra.Command, endpoint string, query url.Values, data map[string]interface{}) ([]byte, error) {
	if !cmd.Flags().Changed("attach") {
		return postJSON(endpoint, query, data)
	}
	return postAttachments(cmd, endpoint, query, data)
}

func postComment(cmd *cobra.Command, endpoint string, query url.Values, content string) ([]byte, error) {
	if !cmd.Flags().Changed("attach") {
		return postText(endpoint, query, content)
	}
	data := map[string]interface{}{}
	if content != "" {
		data["content"] = content
	}
	return postAttachments(cmd, endpoint, query, data)
}

func postAttachments(cmd *cobra.Command, endpoint string, query url.Values, data map[string]interface{}) ([]byte, error) {
	paths, err := cmd.Flags().GetStringArray("attach")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var files []*os.File
	for _, path := range paths {
		if seen[path] {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("open attachment: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("attachment %q must be a regular file", path)
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("open attachment: %w", err)
		}
		defer file.Close()
		files = append(files, file)
		seen[path] = true
	}

	reader, pipe := io.Pipe()
	defer reader.Close()
	writer := multipart.NewWriter(pipe)
	req, err := http.NewRequest(http.MethodPost, todAPIURL(endpoint, query), reader)
	if err != nil {
		pipe.Close()
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pipe.CloseWithError(writeAttachments(writer, data, files))
	}()
	body, err := makeAPICall(req)
	reader.Close()
	<-done
	return body, err
}

func writeAttachments(writer *multipart.Writer, data map[string]interface{}, files []*os.File) error {
	part, err := writer.CreateFormField("data")
	if err != nil {
		return err
	}
	if err := json.NewEncoder(part).Encode(data); err != nil {
		return err
	}
	for _, file := range files {
		// The server matches the exact flag path and stores only its basename.
		part, err := writer.CreateFormFile("attachment", url.QueryEscape(file.Name()))
		if err != nil {
			return err
		}
		if _, err := io.Copy(part, file); err != nil {
			return err
		}
	}
	return writer.Close()
}

func editCommentCommand(kind, endpoint string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edit-comment <comment-id> [content]",
		Short: "Edit " + kind + " comment (use get-comments to list IDs)",
		Args:  markdownContentArgs("file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseCommentId(args[0])
			if err != nil {
				return err
			}
			content, err := readMarkdownContent(cmd, args, "file")
			if err != nil {
				return err
			}
			body, err := postComment(cmd, endpoint, url.Values{"commentId": {id}}, content)
			if err != nil {
				return err
			}
			emit(body)
			return nil
		},
	}
	cmd.Flags().String("file", "", "Read the replacement Markdown from a file (use - for stdin) instead of <content>")
	return cmd
}
