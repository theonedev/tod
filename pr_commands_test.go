package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestPullRequestDiff(t *testing.T) {
	setupTestGitEnvironment(t)
	oldConfig := config
	defer func() { config = oldConfig }()

	for _, test := range []struct {
		name, since, until, patch string
		flags                     []string
		review                    bool
	}{
		{"full", "", "", "diff --git a/file b/file\n+λ\n", nil, false},
		{"since update", "2", "", "+since\n", []string{"--since-update", "2"}, false},
		{"pinned review", "", "3", "", []string{"--until-update", "3", "--for-code-review"}, true},
		{"range", "1", "3", "+change\n", []string{"--since-update", "1", "--until-update", "3", "--for-code-review"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.Method != "GET" || r.URL.Path != "/~api/tod/get-pull-request-diff" ||
					q.Get("reference") != "team/app#42" || q.Has("currentProject") ||
					q.Get("sinceUpdate") != test.since || q.Get("untilUpdate") != test.until ||
					(q.Get("forCodeReview") == "true") != test.review {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				fmt.Fprint(w, test.patch)
			}))
			defer server.Close()
			config = &Config{ServerUrl: server.URL, AccessToken: "test-token"}
			cmd := cloneTestCommand(t, prGetDiffCmd)
			cmd.Flags().String("working-dir", t.TempDir(), "")
			cmd.SetArgs(append([]string{"team/app#42"}, test.flags...))
			var output strings.Builder
			cmd.SetOut(&output)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if got := output.String(); got != test.patch {
				t.Fatalf("got %q, want %q", got, test.patch)
			}
		})
	}
}

func TestInvalidPullRequestDiffRange(t *testing.T) {
	for _, flags := range [][]string{
		{"--since-update", "-1"}, {"--until-update", "0"},
		{"--since-update", "2", "--until-update", "2"},
		{"--since-update", "3", "--until-update", "2"},
	} {
		cmd := cloneTestCommand(t, prGetDiffCmd)
		cmd.SetArgs(append([]string{"team/app#42"}, flags...))
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "update must") {
			t.Errorf("expected invalid update range for %v, got %v", flags, err)
		}
	}
}

func TestMergePullRequest(t *testing.T) {
	setupTestGitEnvironment(t)
	oldConfig := config
	defer func() { config = oldConfig }()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		query := url.Values{"reference": {"app#2"}, "mergePlanToken": {"saved-token"}}
		if r.Method != http.MethodPost || r.URL.Path != "/~api/tod/merge-pull-request" ||
			!reflect.DeepEqual(r.URL.Query(), query) || err != nil || string(body) != "Squash changes" {
			t.Errorf("unexpected merge request: %s %s %q (%v)", r.Method, r.URL, body, err)
		}
	}))
	defer server.Close()
	config = &Config{ServerUrl: server.URL, AccessToken: "test-token"}
	cmd := cloneTestCommand(t, prMergeCmd)
	cmd.Flags().String("working-dir", t.TempDir(), "")
	cmd.SetArgs([]string{"app#2", "saved-token", "--commit-message", "Squash changes"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
}

func TestMergeRequiresPlanToken(t *testing.T) {
	for _, args := range [][]string{{"app#2"}, {"app#2", ""}, {"app#2", " "}} {
		cmd := cloneTestCommand(t, prMergeCmd)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil || len(args) == 2 && !strings.Contains(err.Error(), "<merge-plan-token>") {
			t.Errorf("expected missing plan error for %q, got %v", args, err)
		}
	}
}

func TestPullRequestDrafts(t *testing.T) {
	setupTestGitEnvironment(t)
	oldConfig := config
	defer func() { config = oldConfig }()
	for _, test := range []struct {
		name    string
		command *cobra.Command
		args    []string
		query   url.Values
	}{
		{"comment", prAddCodeCommentCmd, []string{"app#2", "Finding", "--on-file", "app.go", "--from-line", "5", "--to-line", "7", "--draft"},
			url.Values{"reference": {"app#2"}, "filePath": {"app.go"}, "fromLineNumber": {"5"}, "toLineNumber": {"7"}, "draft": {"true"}}},
		{"pinned comment", prAddCodeCommentCmd, []string{"app#2", "Finding", "--on-file", "app.go", "--from-line", "5", "--update-number", "2", "--draft"},
			url.Values{"reference": {"app#2"}, "filePath": {"app.go"}, "fromLineNumber": {"5"}, "toLineNumber": {"5"}, "updateNumber": {"2"}, "draft": {"true"}}},
		{"reply", codeCommentAddReplyCmd, []string{"12", "Fixed", "--draft"},
			url.Values{"commentId": {"12"}, "draft": {"true"}}},
		{"immediate reply", codeCommentAddReplyCmd, []string{"12", "Fixed"},
			url.Values{"commentId": {"12"}}},
		{"all", prPublishDraftsCmd, []string{"app#2"},
			url.Values{"reference": {"app#2"}}},
		{"selected", prPublishDraftsCmd, []string{"app#2", "--update-number", "3", "--action", "REQUEST_CHANGES", "--comment-id", "5", "--reply-id", "7", "--comment-id", "8"},
			url.Values{"reference": {"app#2"}, "updateNumber": {"3"}, "action": {"REQUEST_CHANGES"}, "commentId": {"5", "8"}, "replyId": {"7"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || !reflect.DeepEqual(r.URL.Query(), test.query) {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
			}))
			defer server.Close()
			config = &Config{ServerUrl: server.URL, AccessToken: "test-token"}
			cmd := cloneTestCommand(t, test.command)
			cmd.Flags().String("working-dir", t.TempDir(), "")
			cmd.SetArgs(test.args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInvalidDraftPublication(t *testing.T) {
	for _, args := range [][]string{
		{"3"}, {"--action", "APPROVE"}, {"--update-number", "3"},
		{"--action", "REQUEST_CHANGES", "--update-number", "0"},
		{"--action", "MERGE", "--update-number", "3"}, {"--comment-id", ""}, {"--reply-id", "-1"},
	} {
		cmd := cloneTestCommand(t, prPublishDraftsCmd)
		cmd.SetArgs(append([]string{"app#2"}, args...))
		if err := cmd.Execute(); err == nil {
			t.Errorf("expected invalid publication arguments for %v, got %v", args, err)
		}
	}
}
