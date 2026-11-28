package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestAttachmentCommands(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "first [截图].png")
	second := filepath.Join(dir, "report + data.txt")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("test\x00bytes"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		command  *cobra.Command
		endpoint string
		args     []string
		fileFlag string
	}{
		{issueCreateCmd, "create-issue", []string{"Title", "--project", "app"}, "--description-file"},
		{issueEditCmd, "edit-issue", []string{"app#2"}, "--description-file"},
		{issueAddCommentCmd, "add-issue-comment", []string{"app#2"}, "--file"},
		{issueEditCommentCmd, "edit-issue-comment", []string{"3"}, "--file"},
		{prCreateCmd, "create-pull-request", []string{"Title", "--source-project", "app", "--source-branch", "feature"}, "--description-file"},
		{prEditCmd, "edit-pull-request", []string{"app#2"}, "--description-file"},
		{prAddCommentCmd, "add-pull-request-comment", []string{"app#2"}, "--file"},
		{prEditCommentCmd, "edit-pull-request-comment", []string{"3"}, "--file"},
		{prAddCodeCommentCmd, "add-pull-request-code-comment", []string{"app#2", "--on-file", "app.go", "--from-line", "12"}, "--file"},
		{codeCommentAddReplyCmd, "add-code-comment-reply", []string{"3"}, "--file"},
		{codeCommentResolveCmd, "resolve-code-comment", []string{"3"}, "--note-file"},
		{codeCommentUnresolveCmd, "unresolve-code-comment", []string{"3"}, "--note-file"},
		{prApproveCmd, "approve-pull-request", []string{"71"}, "--summary-file"},
		{prRequestChangesCmd, "request-changes-on-pull-request", []string{"71"}, "--summary-file"},
	} {
		t.Run(c.endpoint, func(t *testing.T) {
			for _, withText := range []bool{false, true} {
				markdown := "Before\n\n![image](<attachment:" + first + ">)\n\nAfter\n"
				called := false
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called = true
					if r.URL.Path != "/~api/tod/"+c.endpoint || r.Method != http.MethodPost {
						t.Errorf("unexpected request: %s %s", r.Method, r.URL)
					}
					reader, err := r.MultipartReader()
					if err != nil {
						t.Error(err)
						return
					}
					part, err := reader.NextPart()
					if err != nil {
						t.Error(err)
						return
					}
					data := map[string]interface{}{}
					if err := json.NewDecoder(part).Decode(&data); err != nil {
						t.Error(err)
						return
					}
					key := "content"
					if c.fileFlag == "--description-file" {
						key = "description"
					}
					if value, ok := data[key]; ok != withText || withText && value != markdown {
						t.Errorf("unexpected %s: %v", key, data)
					}
					var paths []string
					for {
						part, err := reader.NextPart()
						if err == io.EOF {
							break
						}
						if err != nil {
							t.Error(err)
							return
						}
						path, err := url.QueryUnescape(part.FileName())
						if err != nil {
							t.Error(err)
							return
						}
						paths = append(paths, path)
						content, err := io.ReadAll(part)
						if err != nil || part.FormName() != "attachment" || string(content) != "test\x00bytes" {
							t.Errorf("unexpected attachment %q: %q, %v", path, content, err)
						}
					}
					if !slices.Equal(paths, []string{first, second}) {
						t.Errorf("unexpected files: %v", paths)
					}
				}))
				defer server.Close()
				oldConfig := config
				config = &Config{ServerUrl: server.URL}
				defer func() { config = oldConfig }()
				cmd := markdownTestCommand(t, c.command)
				cmd.Flags().String("working-dir", dir, "")
				args := append(slices.Clone(c.args), "--attach", first, "--attach", second, "--attach", first)
				if withText {
					args = append(args, c.fileFlag, "-")
					cmd.SetIn(strings.NewReader(markdown))
				}
				cmd.SetArgs(args)
				if err := cmd.Execute(); err != nil {
					t.Fatal(err)
				}
				if !called {
					t.Fatal("missing request")
				}
			}
		})
	}
}

func TestAttachmentErrors(t *testing.T) {
	cmd := markdownTestCommand(t, codeCommentAddReplyCmd)
	cmd.SetArgs([]string{"3", "--attach", filepath.Join(t.TempDir(), "missing")})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "open attachment") {
		t.Fatalf("expected missing file error, got %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
	}))
	defer server.Close()
	oldConfig := config
	config = &Config{ServerUrl: server.URL}
	defer func() { config = oldConfig }()
	cmd = markdownTestCommand(t, codeCommentAddReplyCmd)
	cmd.SetArgs([]string{"3", "--attach", "go.mod"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "upload too large") {
		t.Fatalf("expected server error, got %v", err)
	}
}
