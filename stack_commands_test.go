package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func stackServer(t *testing.T, gitRoot string, api http.HandlerFunc) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/~api/tod/get-clone-roots", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"http":"http://%s"}`, r.Host)
	})
	mux.HandleFunc("/~api/", api)
	if gitRoot != "" {
		git, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		mux.Handle("/", &cgi.Handler{Path: git, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + gitRoot, "GIT_HTTP_EXPORT_ALL=1"}})
	}
	server := httptest.NewServer(mux)
	old := config
	t.Cleanup(func() { server.Close(); config = old })
	config = &Config{ServerUrl: server.URL, AccessToken: "test-token"}
	return server.URL
}

func runTestCommand(t *testing.T, dir string, command *cobra.Command, args ...string) (string, string, error) {
	t.Helper()
	cmd := cloneTestCommand(t, command)
	cmd.SilenceUsage = true
	if cmd.Flags().Lookup("working-dir") == nil {
		cmd.Flags().String("working-dir", "", "")
	}
	if err := cmd.Flags().Set("working-dir", dir); err != nil {
		t.Fatal(err)
	}
	var out, log strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&log)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), log.String(), err
}

const twoLayer = `{"project":"app","selected":"APP-2","state":"STACKED","trunk":"release","trunkHead":"a","mergePath":["APP-1","APP-2"],"remaining":["APP-3","APP-4"],"errors":[],"members":[
{"reference":"APP-1","title":"Core","sourceBranch":"core","targetBranch":"release","headCommitHash":"b"},
{"reference":"APP-2","title":"API","sourceBranch":"api","targetBranch":"core","headCommitHash":"c","blockingAncestor":"APP-1","mergeBlocker":"Waiting for approvals"},
{"reference":"APP-3","title":"Web","sourceBranch":"web","targetBranch":"api","headCommitHash":"d","sourceOutdated":true,"mergeBlocker":"Waiting for builds"},
{"reference":"APP-4","title":"CLI","sourceBranch":"cli","targetBranch":"core","headCommitHash":"e"}]}`

func TestPRStack(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	snapshot := twoLayer
	step := `{"reference":"APP-3","source":"web","target":"api","sourceTip":"d","targetTip":"c"}`
	selection := "APP-2"
	reads := 0
	server := stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch filepath.Base(r.URL.Path) {
		case "query-pull-requests":
			if q.Get("project") != "app" || q.Has("currentProject") {
				t.Errorf("unexpected project selection %s", r.URL)
			}
			fmt.Fprint(w, `[{"sourceProject":"fork","sourceBranch":"api","number":5},{"sourceProject":"app","sourceBranch":"api","number":2}]`)
		case "get-pull-request-stack":
			if q.Has("scope") || q.Get("reference") != "APP-2" && q.Get("reference") != "app#2" {
				t.Errorf("unexpected stack read %s", r.URL)
			}
			reads++
			fmt.Fprint(w, snapshot)
		case "get-pull-request-rebase-plan":
			if q.Get("scope") != "ENTIRE_STACK" || r.Method != "GET" {
				t.Errorf("unexpected plan %s", r.URL)
			}
			reads++
			fmt.Fprintf(w, `{"project":"app","selected":"%s","rebasePlan":{"scope":"ENTIRE_STACK","steps":[%s]},"rebasePlanToken":"secret"}`, selection, step)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	out, _, err := runTestCommand(t, dir, prStackCmd, "APP-2")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"app  release", "├── #2 api  API *\n", "│   └── #3 web  Web [outdated]\n", "└── #4 cli", "#1 → #2", "#3, #4", "whole stack"} {
		if !strings.Contains(out, part) {
			t.Errorf("missing %q in %s", part, out)
		}
	}
	repo := createTestRepository(t, filepath.Join(dir, "repo"), map[string]string{"file": "data"})
	runTestGit(t, repo, "remote", "add", "origin", server+"/app.git")
	runTestGit(t, repo, "branch", "-M", "api")
	inferred, _, err := runTestCommand(t, repo, prStackCmd)
	if err != nil || inferred != out {
		t.Fatalf("inferred %q, %v", inferred, err)
	}
	runTestGit(t, repo, "switch", "--detach")
	if _, _, err := runTestCommand(t, repo, prStackCmd); err == nil || !strings.Contains(err.Error(), "Supply a PR") {
		t.Fatal(err)
	}
	for _, change := range []string{"", "tip", "empty", "selection", "invalid"} {
		reads = 0
		switch change {
		case "tip":
			step = strings.ReplaceAll(step, `"c"`, `"wrong"`)
		case "empty":
			step = ""
		case "selection":
			selection = "APP-1"
		case "invalid":
			snapshot = `{"state":"INVALID","members":[],"errors":[{"message":"Cycle","references":["APP-2"],"branches":[{"source":"api","target":"api"}]}]}`
		}
		jsonOut, _, err := runTestCommand(t, dir, prStackCmd, "APP-2", "--json")
		mismatch := change == "tip" || change == "selection"
		invalid := change == "invalid"
		if (err != nil) != mismatch || !json.Valid([]byte(jsonOut)) || strings.Contains(jsonOut, "secret") ||
			strings.Contains(jsonOut, "rebasePlan") != (!mismatch && !invalid) || (reads != 2 && !invalid) || (invalid && reads != 1) {
			t.Errorf("%s %d %s %v", change, reads, jsonOut, err)
		}
	}
}

func TestLocalScopes(t *testing.T) {
	var s stackSnapshot
	if err := json.Unmarshal([]byte(twoLayer), &s); err != nil {
		t.Fatal(err)
	}
	for scope, want := range map[stackScope]string{single: "api", parents: "core api", subtree: "api web", entireStack: "core api web cli"} {
		sources, err := s.sources(scope)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, s := range sources {
			names = append(names, s.Source)
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s: %s", scope, got)
		}
	}
}

func TestProposedPullRequestTargetBranch(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	reads := 0
	stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		reads++
		q := r.URL.Query()
		if q.Get("sourceProject") != "app" || q.Has("targetProject") {
			t.Errorf("unexpected %s", r.URL)
		}
		if r.Method == "GET" {
			if q.Get("targetBranch") != "core" || q.Get("sourceBranch") != "api" {
				t.Errorf("unexpected %s", r.URL)
			}
		} else {
			var data map[string]any
			err := json.NewDecoder(r.Body).Decode(&data)
			if err != nil || !reflect.DeepEqual(data, map[string]any{"title": "API", "targetBranch": "core", "sourceBranch": "api"}) {
				t.Errorf("unexpected payload %v %v", data, err)
			}
			fmt.Fprint(w, `{"reference":"APP-2"}`)
		}
	})
	for _, c := range []*cobra.Command{prGetTitleAndDescriptionRequirementCmd, prGetCommitMessageRequirementCmd, prCreateCmd} {
		args := []string{"--target-branch", "core", "--source-branch", "api", "--source-project", "app"}
		if c == prCreateCmd {
			args = append(args, "API")
		}
		if _, _, err := runTestCommand(t, dir, c, args...); err != nil {
			t.Errorf("%s: %v", c.Use, err)
		}
	}
	if reads != 3 {
		t.Fatalf("got %d requests", reads)
	}
}

func TestReadPublishedHeads(t *testing.T) {
	for _, final := range []string{"ready", "MISSING_BRANCH", "PENDING_PR_UPDATE"} {
		t.Run(final, func(t *testing.T) {
			calls := 0
			server := stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
				calls++
				code := "PENDING_PR_UPDATE"
				if calls > 1 {
					if final == "ready" {
						fmt.Fprint(w, "ok")
						return
					}
					code = final
				}
				w.WriteHeader(409)
				fmt.Fprintf(w, `{"code":"%s","branch":"api","reference":"APP-2"}`, code)
			})
			req, _ := http.NewRequest("GET", server+"/~api/tod/get-pull-request", nil)
			data, err := readPublishedHeads(req, 50*time.Millisecond, 5*time.Millisecond)
			if final == "ready" {
				if err != nil || string(data) != "ok" || calls != 2 {
					t.Fatal(calls, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), final) || !strings.Contains(err.Error(), "api") || final == "MISSING_BRANCH" && calls != 2 {
				t.Fatal(calls, err)
			}
		})
	}
}

func TestRebaseAPI(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	for _, scope := range []stackScope{single, parents, subtree, entireStack} {
		t.Run(string(scope), func(t *testing.T) {
			posts := 0
			stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("reference") != "APP-2" || r.URL.Query().Get("scope") != string(scope) {
					t.Errorf("bad query %s", r.URL)
				}
				switch filepath.Base(r.URL.Path) {
				case "get-pull-request-rebase-plan":
					fmt.Fprintf(w, `{"project":"app","selected":"APP-2","rebasePlan":{"scope":"%s","steps":[]},"rebasePlanToken":"fresh"}`, scope)
				case "rebase-pull-request":
					posts++
					data, _ := io.ReadAll(r.Body)
					if string(data) != `{"rebasePlanToken":"fresh"}` {
						t.Errorf("unexpected body %s", data)
					}
					if posts > 1 {
						http.Error(w, `{"code":"STALE_REBASE_PLAN"}`, 409)
						return
					}
					fmt.Fprintf(w, `{"project":"app","selected":"APP-2","scope":"%s","steps":[]}`, scope)
				default:
					t.Errorf("unexpected call %s", r.URL)
				}
			})
			args := []string{"APP-2", "--json"}
			if scope != single {
				args = append(args, scope.flag())
			}
			for i := 0; i < 3; i++ {
				flags := args
				if i == 0 {
					flags = append(flags, "--dry-run")
				}
				if i == 2 {
					flags = append(flags, "--ignore-local-changes")
				}
				out, _, err := runTestCommand(t, dir, prRebaseCmd, flags...)
				if (i == 2) != (err != nil) || err != nil && !strings.Contains(err.Error(), "STALE_REBASE_PLAN") || posts != i || !strings.Contains(out, `"status":"skipped"`) || strings.Contains(out, "fresh") || !strings.Contains(out, `"steps":[]`) {
					t.Errorf("%d: %s %v (%d posts)", i, out, err, posts)
				}
			}
		})
	}
}

func TestInvalidStackFlags(t *testing.T) {
	configBefore := config
	config = nil
	defer func() { config = configBefore }()
	for _, cmd := range []*cobra.Command{prCheckoutCmd, prSyncCmd, prRebaseCmd} {
		if _, _, err := runTestCommand(t, t.TempDir(), cmd, "2", "--parents", "--all"); err == nil {
			t.Error("accepted conflicting scopes")
		}
	}
	for _, args := range [][]string{{"--abort", "--continue"}, {"--abort", "2"}, {"--continue", "--ignore-local-changes"}, {"--abort", "--subtree"}, {"--dry-run", "--ignore-local-changes"}} {
		if _, _, err := runTestCommand(t, t.TempDir(), prRebaseCmd, args...); err == nil {
			t.Error(args)
		}
	}
}

type testStackRepo struct {
	dir, bare, base, head string
}

func makeStackRepo(t *testing.T, api http.HandlerFunc) testStackRepo {
	t.Helper()
	setupTestGitEnvironment(t)
	root := t.TempDir()
	seed := createTestRepository(t, filepath.Join(root, "seed"), map[string]string{"shared": "base\n", ".gitignore": "ignored\n"})
	runTestGit(t, seed, "branch", "-M", "main")
	base := runTestGit(t, seed, "rev-parse", "HEAD")
	runTestGit(t, seed, "switch", "-c", "core")
	writeTestFile(t, filepath.Join(seed, "shared"), "core\n")
	commitTestRepository(t, seed, "core")
	head := runTestGit(t, seed, "rev-parse", "HEAD")
	runTestGit(t, seed, "branch", "api")
	runTestGit(t, seed, "switch", "main")
	runTestGit(t, root, "clone", "--bare", seed, "app.git")
	server := stackServer(t, root, api)
	runTestGit(t, root, "clone", server+"/app.git", "repo")
	return testStackRepo{filepath.Join(root, "repo"), filepath.Join(root, "app.git"), base, head}
}

func (s testStackRepo) snapshot(w http.ResponseWriter) {
	fmt.Fprintf(w, `{"project":"app","selected":"APP-2","state":"STACKED","trunk":"main","trunkHead":"%s","mergePath":["APP-1","APP-2"],"remaining":[],"errors":[],"members":[
	{"reference":"APP-1","sourceBranch":"core","targetBranch":"main","headCommitHash":"%s"},
	{"reference":"APP-2","sourceBranch":"api","targetBranch":"core","headCommitHash":"%s"}]}`, s.base, s.head, s.head)
}

func (s testStackRepo) detail(w http.ResponseWriter) {
	fmt.Fprintf(w, `{"reference":"APP-2","status":"OPEN (ready to merge)","sourceBranch":"api","targetBranch":"core","sourceProject":"app","targetProject":"app","headCommitHash":"%s","targetHeadCommitHash":"%s","updates":[{"headCommitHash":"%s","targetHeadCommitHash":"%s"}]}`, s.head, s.head, s.head, s.base)
}

func TestCheckoutAndSync(t *testing.T) {
	var repo testStackRepo
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		if filepath.Base(r.URL.Path) == "get-pull-request" {
			repo.detail(w)
			return
		}
		if filepath.Base(r.URL.Path) != "get-pull-request-stack" || r.URL.Query().Has("scope") {
			t.Errorf("unexpected %s", r.URL)
		}
		repo.snapshot(w)
	})
	runTestGit(t, repo.dir, "branch", "core", repo.base)
	out, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, "2", "--parents", "--json")
	if err == nil || !strings.Contains(out, `"action":"blocked"`) || !strings.Contains(out, `"action":"created"`) || !strings.Contains(out, `"checkout":"api"`) {
		t.Fatal(out, err)
	}
	out, _, err = runTestCommand(t, repo.dir, prCheckoutCmd, "2", "--parents")
	if err == nil || !strings.Contains(out, "Checkout for APP-2 and its ancestors (incomplete)") ||
		!strings.Contains(out, "core  blocked") || !strings.Contains(out, "no upstream") || !strings.Contains(out, "On branch api") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, "origin/api", "rev-parse", "--abbrev-ref", "api@{upstream}")
	runTestGit(t, repo.dir, "branch", "--set-upstream-to=origin/core", "core")
	worktree := filepath.Join(t.TempDir(), "linked")
	runTestGit(t, repo.dir, "worktree", "add", worktree, "core")
	out, _, err = runTestCommand(t, repo.dir, prSyncCmd, "2", "--parents", "--json")
	if err == nil || !strings.Contains(out, "linked") || !strings.Contains(out, `"action":"unchanged"`) {
		t.Fatal(out, err)
	}
	out, _, err = runTestCommand(t, repo.dir, prSyncCmd, "2")
	if err != nil || strings.Contains(out, "core") || !strings.Contains(out, "api  unchanged") || !strings.Contains(out, "On branch api") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, repo.base, "rev-parse", "core")
	assertTestGitOutput(t, repo.dir, repo.base, "rev-parse", "main")
	assertTestGitOutput(t, repo.dir, repo.head, "rev-parse", "origin/core")
	assertTestGitOutput(t, repo.dir, "", "status", "--porcelain")
	if _, err := os.Stat(filepath.Join(worktree, "shared")); err != nil {
		t.Fatal(err)
	}
}

func TestRebaseReadableOutput(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	posts := 0
	stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-rebase-plan":
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"private","rebasePlan":{"scope":"SINGLE","steps":[{"reference":"APP-2","source":"api","target":"core","sourceTip":"123456789abcdef","targetTip":"abcdef012345678"}]}}`)
		case "rebase-pull-request":
			posts++
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","scope":"SINGLE","steps":[{"reference":"APP-2","source":"api","target":"core","status":"updated","oldHead":"123456789abcdef","newHead":"fedcba987654321"}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	out, _, err := runTestCommand(t, dir, prRebaseCmd, "APP-2", "--dry-run")
	if err != nil || posts != 0 || !strings.Contains(out, "Rebase preview for APP-2") || !strings.Contains(out, "api (12345678) onto core (abcdef01)") || strings.Contains(out, "private") {
		t.Fatal(out, err)
	}
	out, _, err = runTestCommand(t, dir, prRebaseCmd, "APP-2")
	if err != nil || !strings.Contains(out, "Rebased APP-2 (api onto core)  12345678 → fedcba98") || !strings.Contains(out, "Local checks skipped") || strings.Contains(out, "private") {
		t.Fatal(out, err)
	}
	out, _, err = runTestCommand(t, dir, prRebaseCmd, "APP-2", "--json")
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"newHead":"fedcba987654321"`) || strings.Contains(out, "private") {
		t.Fatal(out, err)
	}
}

func TestPRStackCommands(t *testing.T) {
	for _, want := range []*cobra.Command{prStackCmd, prCheckoutCmd, prSyncCmd, prRebaseCmd} {
		got, _, err := rootCmd.Find([]string{"pr", want.Name()})
		if err != nil || got != want {
			t.Errorf("pr %s: %v, %v", want.Name(), got, err)
		}
	}
	if _, _, err := rootCmd.Find([]string{"stack"}); err == nil {
		t.Error("unexpected top-level stack command")
	}
}

func TestOrdinaryPRWithoutStack(t *testing.T) {
	var repo testStackRepo
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request":
			if q.Get("reference") != "app#2" || q.Has("currentProject") {
				t.Errorf("unexpected PR read %s", r.URL)
			}
			repo.detail(w)
		case "query-pull-requests":
			if q.Get("project") != "app" || q.Has("currentProject") {
				t.Errorf("unexpected project selection %s", r.URL)
			}
			fmt.Fprint(w, `[{"sourceProject":"app","sourceBranch":"api","number":2}]`)
		case "get-pull-request-rebase-plan":
			if q.Get("scope") != "SINGLE" || q.Get("reference") != "app#2" {
				t.Errorf("unexpected preview %s", r.URL)
			}
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"fresh","rebasePlan":{"scope":"SINGLE","steps":[]}}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	out, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, "2", "--json")
	if err != nil || !strings.Contains(out, `"checkout":"api"`) || !strings.Contains(out, `"action":"created"`) {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, "origin/api", "rev-parse", "--abbrev-ref", "api@{upstream}")
	for _, cmd := range []*cobra.Command{prSyncCmd, prRebaseCmd} {
		args := []string{"--json"}
		if cmd == prRebaseCmd {
			args = append(args, "--dry-run")
		}
		out, _, err = runTestCommand(t, repo.dir, cmd, args...)
		if err != nil || !strings.Contains(out, `"scope":"SINGLE"`) || !strings.Contains(out, `"selected":"APP-2"`) {
			t.Fatal(out, err)
		}
	}
	assertTestGitOutput(t, repo.dir, "api", "branch", "--show-current")
	assertTestGitOutput(t, repo.dir, "api\nmain", "branch", "--format=%(refname:short)")
}

func TestScopedCheckoutForWrite(t *testing.T) {
	var repo testStackRepo
	allow := false
	checks := 0
	detail := ""
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-stack":
			repo.snapshot(w)
		case "get-pull-request":
			checks++
			q := r.URL.Query()
			if q.Get("reference") != "APP-2" || q.Get("forWrite") != "true" {
				t.Errorf("unexpected permission check %s", r.URL)
			}
			if !allow {
				http.Error(w, "write denied", http.StatusForbidden)
				return
			}
			fmt.Fprint(w, detail)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	before := runTestGit(t, repo.dir, "show-ref")
	args := []string{"2", "--parents", "--for-write", "--json"}
	if _, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, args...); err == nil || !strings.Contains(err.Error(), "write denied") {
		t.Fatal(err)
	}
	assertTestGitOutput(t, repo.dir, before, "show-ref")
	assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
	allow = true
	valid := fmt.Sprintf(`{"reference":"APP-2","status":"OPEN","sourceProject":"app","targetProject":"app","sourceBranch":"api","targetBranch":"core","headCommitHash":"%s","targetHeadCommitHash":"%s","stack":{"trunk":"main","mergePath":["APP-1","APP-2"],"remaining":[]}}`, repo.head, repo.head)
	for _, change := range [][2]string{
		{`"trunk":"main","mergePath":["APP-1","APP-2"]`, `"trunk":"core","mergePath":["APP-2"]`},
		{`"targetBranch":"core"`, `"targetBranch":"main"`},
		{`"reference":"APP-2"`, `"reference":"APP-1"`},
		{repo.head, repo.base},
		{`"remaining":[]`, `"remaining":["APP-3"]`},
	} {
		detail = strings.Replace(valid, change[0], change[1], 1)
		if _, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, args...); err == nil || !strings.Contains(err.Error(), "changed") {
			t.Fatalf("accepted changed PR %s: %v", detail, err)
		}
		assertTestGitOutput(t, repo.dir, before, "show-ref")
		assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
	}
	detail = valid
	checks = 0
	out, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, args...)
	if err != nil || checks != 1 || strings.Count(out, `"action":"created"`) != 2 || !strings.Contains(out, `"checkout":"api"`) {
		t.Fatal(out, checks, err)
	}
}

func TestWrongStackSelection(t *testing.T) {
	var repo testStackRepo
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) { repo.snapshot(w) })
	runTestGit(t, repo.dir, "branch", "core", repo.base)
	runTestGit(t, repo.dir, "branch", "--set-upstream-to=origin/core", "core")
	before := runTestGit(t, repo.dir, "show-ref")
	for _, cmd := range []*cobra.Command{prSyncCmd, prCheckoutCmd} {
		for _, ref := range []string{"1", "#1", "app#1", "APP-1", "OTHER-2", "other#2"} {
			if _, _, err := runTestCommand(t, repo.dir, cmd, ref, "--parents"); err == nil || !strings.Contains(err.Error(), "selection") {
				t.Fatalf("%s %s: %v", cmd.Name(), ref, err)
			}
			assertTestGitOutput(t, repo.dir, before, "show-ref")
			assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
		}
	}
	if _, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, "app#2", "--parents"); err != nil {
		t.Fatal(err)
	}
}

func TestRestrictedCloneCheckout(t *testing.T) {
	var repo testStackRepo
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) { repo.detail(w) })
	for _, flag := range []string{"--single-branch", "--depth=1"} {
		t.Run(flag, func(t *testing.T) {
			dir := t.TempDir()
			runTestGit(t, dir, "clone", flag, config.ServerUrl+"/app.git", ".")
			for range 2 {
				if out, _, err := runTestCommand(t, dir, prCheckoutCmd, "2"); err != nil {
					t.Fatal(out, err)
				}
			}
			assertTestGitOutput(t, dir, "api", "branch", "--show-current")
			assertTestGitOutput(t, dir, "origin/api", "rev-parse", "--abbrev-ref", "@{upstream}")
			assertTestGitOutput(t, dir, "+refs/heads/main:refs/remotes/origin/main\n+refs/heads/api:refs/remotes/origin/api", "config", "--get-all", "remote.origin.fetch")
		})
	}
}

func TestForkCheckoutSafety(t *testing.T) {
	for _, state := range []string{"ignored", "diverged", "wrong upstream", "ahead", "tag"} {
		t.Run(state, func(t *testing.T) {
			var repo testStackRepo
			repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"reference":"app#2","status":"OPEN","sourceProject":"fork","targetProject":"app","sourceBranch":"api","targetBranch":"main","headCommitHash":"%s"}`, repo.head)
			})
			dir := repo.dir
			runTestGit(t, filepath.Dir(dir), "clone", "--bare", repo.bare, "fork.git")
			fork := config.ServerUrl + "/fork.git"
			args := []string{"app#2", "--json"}
			if state == "wrong upstream" || state == "ahead" {
				runTestGit(t, dir, "remote", "set-url", "origin", fork)
			} else {
				args = append(args, "--for-write")
			}
			ignored := filepath.Join(dir, "ignored")
			switch state {
			case "ignored", "ahead":
				runTestGit(t, dir, "switch", "-c", "api", "--track", "origin/api")
				writeTestFile(t, ignored, "committed")
				runTestGit(t, dir, "add", "-f", "ignored")
				commitTestRepository(t, dir, "ahead")
				runTestGit(t, dir, "switch", "main")
				if state == "ignored" {
					writeTestFile(t, ignored, "local")
				}
			case "diverged":
				runTestGit(t, dir, "switch", "-c", "api")
				runTestGit(t, dir, "branch", "--set-upstream-to=origin/api")
				writeTestFile(t, filepath.Join(dir, "shared"), "diverged")
				commitTestRepository(t, dir, "diverged")
				runTestGit(t, dir, "switch", "main")
			case "wrong upstream":
				runTestGit(t, dir, "branch", "--track", "api", "origin/main")
			case "tag":
				runTestGit(t, dir, "tag", "api")
			}
			before := runTestGit(t, dir, "show-ref")
			settings := runTestGit(t, dir, "config", "--local", "--list")
			out, log, err := runTestCommand(t, dir, prCheckoutCmd, args...)
			switch state {
			case "tag", "ahead":
				if err != nil || !strings.Contains(out, `"checkout":"api"`) {
					t.Fatal(out, log, err)
				}
				assertTestGitOutput(t, dir, fork, "remote", "get-url", "origin")
				assertTestGitOutput(t, dir, "refs/heads/api", "symbolic-ref", "HEAD")
				assertTestGitOutput(t, dir, "origin/api", "rev-parse", "--abbrev-ref", "@{upstream}")
				if state == "tag" {
					assertTestGitOutput(t, dir, repo.head, "rev-parse", "HEAD")
					assertTestGitOutput(t, dir, repo.base, "rev-parse", "refs/tags/api")
				} else if !strings.Contains(out, `"action":"ahead"`) || !strings.Contains(log, "ahead") {
					t.Fatal(out, log)
				}
			default:
				if err == nil || !strings.Contains(out, `"action":"blocked"`) {
					t.Fatal(out, log, err)
				}
				assertTestGitOutput(t, dir, "main", "branch", "--show-current")
				assertTestGitOutput(t, dir, before, "show-ref")
				assertTestGitOutput(t, dir, settings, "config", "--local", "--list")
				if state == "ignored" {
					if data, err := os.ReadFile(ignored); err != nil || string(data) != "local" {
						t.Fatal(string(data), err)
					}
				}
			}
		})
	}
}

func TestClosedAndForkCheckout(t *testing.T) {
	var repo testStackRepo
	status, source := "MERGED", "app"
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		if filepath.Base(r.URL.Path) != "get-pull-request" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if r.URL.Query().Get("forWrite") == "true" && r.URL.Query().Get("reference") == "app#3" {
			http.Error(w, "write denied", http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"reference":"app#2","status":"%s","sourceProject":"%s","targetProject":"app","sourceBranch":"feature","headCommitHash":"%s"}`, status, source, repo.head)
	})
	origin := runTestGit(t, repo.dir, "remote", "get-url", "origin")
	for _, src := range []string{"app", "fork"} {
		if src == "fork" {
			status, source = "OPEN", src
		}
		out, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, "2", "--json")
		if err != nil || !strings.Contains(out, `"checkout":null`) || !strings.Contains(out, `"branches":[]`) {
			t.Fatal(out, err)
		}
		assertTestGitOutput(t, repo.dir, "", "branch", "--show-current")
		assertTestGitOutput(t, repo.dir, repo.head, "rev-parse", "HEAD")
		assertTestGitOutput(t, repo.dir, origin, "remote", "get-url", "origin")
		if _, _, err := runTestCommand(t, repo.dir, prSyncCmd, "2"); err == nil {
			t.Fatal("sync accepted a closed or cross-project PR")
		}
		runTestGit(t, repo.dir, "switch", "main")
	}
	if _, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, "3", "--for-write"); err == nil || !strings.Contains(err.Error(), "write denied") {
		t.Fatal(err)
	}
	assertTestGitOutput(t, repo.dir, origin, "remote", "get-url", "origin")
	assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
	runTestGit(t, filepath.Dir(repo.dir), "clone", "--bare", repo.bare, "fork.git")
	out, _, err := runTestCommand(t, repo.dir, prCheckoutCmd, "2", "--for-write", "--json")
	if err != nil || !strings.Contains(out, `"checkout":"feature"`) {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, config.ServerUrl+"/fork.git", "remote", "get-url", "origin")
	assertTestGitOutput(t, repo.dir, "origin/feature", "rev-parse", "--abbrev-ref", "feature@{upstream}")
	assertTestGitOutput(t, repo.dir, repo.head, "rev-parse", "HEAD")
}
