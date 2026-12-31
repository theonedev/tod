package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestStructuredOutput(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	const item = `{"id":9007199254740993,"reference":"APP-2"}`
	const list = "[" + item + "]"
	stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("json") {
			t.Error("output option sent to server")
		}
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request", "approve-pull-request":
			fmt.Fprint(w, item)
		case "query-issues":
			fmt.Fprint(w, list)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	for _, c := range []struct {
		cmd  *cobra.Command
		args []string
		want string
	}{
		{prGetCmd, []string{"APP-2"}, item},
		{prApproveCmd, []string{"APP-2", "1"}, item},
		{issueListCmd, []string{"--count", "1"}, list},
	} {
		for _, flag := range [][]string{nil, {"--json"}} {
			out, log, err := runTestCommand(t, dir, c.cmd, append(c.args, flag...)...)
			if err != nil || out != c.want+"\n" || strings.Contains(log, "--offset") != (c.cmd == issueListCmd) {
				t.Errorf("%s %v: %q %q %v", c.cmd.Name(), flag, out, log, err)
			}
		}
	}
	for _, cmd := range []*cobra.Command{prGetDiffCmd, buildGetLogCmd, buildGetSpecSchemaCmd, projectCurrentCmd, downloadCmd, issueCreateBranchCmd} {
		if cmd.Flags().Lookup("json") != nil {
			t.Errorf("unexpected JSON flag on %s", cmd.CommandPath())
		}
	}
}

func TestUnitTestReportOutput(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	const artifact = "\x00\xff\x01"
	calls := 0
	stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Has("artifactPath") {
			fmt.Fprint(w, artifact)
		} else {
			fmt.Fprint(w, `{"testSuites":[]}`)
		}
	})
	out, _, err := runTestCommand(t, dir, buildGetUnitTestReportCmd, "APP-2", "tests", "--json")
	if err != nil || out != "{\"testSuites\":[]}\n" {
		t.Fatal(out, err)
	}
	args := []string{"APP-2", "tests", "--artifact", "artifacts/a.bin"}
	out, _, err = runTestCommand(t, dir, buildGetUnitTestReportCmd, args...)
	if err != nil || out != artifact {
		t.Fatalf("artifact %q, %v", out, err)
	}
	if _, _, err = runTestCommand(t, dir, buildGetUnitTestReportCmd, append(args, "--json")...); err == nil || calls != 2 {
		t.Fatal("artifact and JSON must conflict before a request", calls, err)
	}
}

func TestIssueCheckoutOutput(t *testing.T) {
	repo := makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-issue":
			if r.URL.Query().Get("forWrite") != "true" {
				t.Error("expected permission check")
			}
			fmt.Fprint(w, `{"Project":"app","reference":"APP-2"}`)
		case "ensure-issue-branch":
			fmt.Fprint(w, "api")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	out, log, err := runTestCommand(t, repo.dir, issueCheckoutCmd, "2", "--for-write", "--json")
	var got issueCheckoutResult
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || got != (issueCheckoutResult{Project: "app", Reference: "APP-2", Branch: "api"}) || !strings.Contains(log, "git fetch") {
		t.Fatal(out, log, err)
	}
	assertTestGitOutput(t, repo.dir, "api", "branch", "--show-current")
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "uncommitted")
	out, _, err = runTestCommand(t, repo.dir, issueCheckoutCmd, "2", "--for-write", "--json")
	if err == nil || json.Unmarshal([]byte(out), &got) != nil || got.Branch != "api" || !strings.Contains(got.Error, "uncommitted") {
		t.Fatal(out, err)
	}
}

func TestSpecCheckOutput(t *testing.T) {
	reject := false
	repo := makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		if filepath.Base(r.URL.Path) != "check-build-spec" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if reject {
			http.Error(w, "invalid job", http.StatusNotAcceptable)
		} else {
			fmt.Fprint(w, "jobs: []\n")
		}
	})
	path := filepath.Join(repo.dir, ".onedev-buildspec.yml")
	writeTestFile(t, path, "jobs: []\n")
	for _, invalid := range []bool{false, true} {
		reject = invalid
		if invalid {
			writeTestFile(t, path, "invalid")
		}
		out, log, err := runTestCommand(t, repo.dir, buildCheckSpecCmd, "--json")
		var got buildSpecCheckResult
		if (err != nil) != invalid || json.Unmarshal([]byte(out), &got) != nil || got.Valid == invalid || got.Updated || filepath.Base(got.Path) != ".onedev-buildspec.yml" || strings.Contains(got.Error, "invalid job") != invalid || !strings.Contains(log, "Checking build spec") {
			t.Fatal(out, log, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "invalid" {
		t.Fatal(string(data), err)
	}
}

func TestBuildRunOutput(t *testing.T) {
	status := "SUCCESSFUL"
	repo := makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/~api/tod/run-job":
			fmt.Fprint(w, `{"id":42,"number":2,"reference":"APP-2","link":"https://example.test/2"}`)
		case "/~api/streaming/build-logs/42":
			frame := func(s string, sign int32) {
				binary.Write(w, binary.BigEndian, sign*int32(len(s)))
				fmt.Fprint(w, s)
			}
			frame("RUNNING", -1)
			frame(`{"messages":[{"text":"building","style":{"color":"fg-default","backgroundColor":"bg-default","bold":false}}]}`, 1)
			if status != "" {
				frame(status, -1)
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	runTestGit(t, repo.bare, "config", "http.receivepack", "true")
	writeTestFile(t, filepath.Join(repo.dir, ".onedev-buildspec.yml"), "jobs: []\n")
	out, log, err := runTestCommand(t, repo.dir, buildRunCmd, "ci", "--branch", "main")
	if err != nil || !strings.Contains(out, "Build #2 is successful") || strings.Contains(out, "building") || !strings.Contains(log, "building") {
		t.Fatal(out, log, err)
	}
	for _, final := range []string{"SUCCESSFUL", "FAILED", "CANCELLED", "TIMED_OUT", ""} {
		status = final
		args := []string{"ci", "--json", "--branch", "main"}
		if status == "SUCCESSFUL" {
			args = []string{"ci", "--json", "--local"}
		}
		out, log, err = runTestCommand(t, repo.dir, buildRunCmd, args...)
		var got buildRunResult
		if (err != nil) != (status == "") || json.Unmarshal([]byte(out), &got) != nil || got.ID != 42 || got.Number != 2 || got.Reference != "APP-2" || got.Link != "https://example.test/2" || !strings.Contains(log, "building") {
			t.Fatal(out, log, err)
		}
		if status == "" {
			if got.Error == "" || got.Status != "RUNNING" {
				t.Fatal(out)
			}
		} else if got.Status != status || got.Error != "" {
			t.Fatal(out)
		}
	}
}
