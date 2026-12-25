package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
