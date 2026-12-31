package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (s testStackRepo) conflicts(w http.ResponseWriter, scope stackScope, request string, token string) {
	if request == "get-pull-request-rebase-plan" {
		fmt.Fprintf(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"opaque","rebasePlan":{"scope":"%s","steps":[{"reference":"APP-2","source":"api","target":"core","sourceTip":"%s","targetTip":"%s"}]}}`, scope, s.head, s.head)
		return
	}
	if request == "rebase-pull-request" {
		fmt.Fprintf(w, `{"project":"app","selected":"APP-2","scope":"%s","steps":[{"reference":"APP-2","source":"api","target":"core","oldHead":"%s","newHead":null,"status":"failed","reason":"CONFLICT","message":"Replay conflict"}],"pendingResolution":`, scope, s.head)
		defer fmt.Fprint(w, "}")
	}
	fmt.Fprintf(w, `{"reference":"APP-2","sourceBranch":"api","sourceHead":"%s","targetBranch":"core","targetHead":"%s","status":"CONFLICTS","conflict":{"token":"%s","commit":"%s",
	"changes":{"dir/clean":{"mode":33188,"content":"Y2xlYW4K"}},
	"files":{"shared":{"base":{"mode":33188,"content":"YmFzZQo="},"ours":{"mode":33188,"content":"b3Vycwo="},"theirs":{"mode":33188,"content":"dGhlaXJzCg=="}},
	"script":{"base":null,"ours":{"mode":33261,"content":"YQo="},"theirs":{"mode":33261,"content":"Ygo="}},
	"delete":{"base":{"mode":33188,"content":"YQo="},"ours":null,"theirs":{"mode":33188,"content":"Ygo="}}}}}`, s.head, s.head, token, s.base)
}

func editResolution(t *testing.T, dir string) {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, "shared"), "edited\n")
	writeTestFile(t, filepath.Join(dir, "script"), "")
	if err := os.Remove(filepath.Join(dir, "delete")); err != nil {
		t.Fatal(err)
	}
}

func TestResolveRebase(t *testing.T) {
	for _, scope := range []stackScope{single, parents} {
		t.Run(string(scope), func(t *testing.T) {
			var repo testStackRepo
			posts, plans := 0, 0
			repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
				name := filepath.Base(r.URL.Path)
				q := r.URL.Query()
				switch name {
				case "get-pull-request-rebase-plan", "rebase-pull-request":
					if name == "get-pull-request-rebase-plan" {
						plans++
					}
					if posts == 2 {
						if scope == single || q.Get("reference") != "APP-2" || q.Get("scope") != "PARENTS" {
							t.Errorf("unexpected replan %s", r.URL)
						}
						if name == "get-pull-request-rebase-plan" {
							fmt.Fprint(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"next","rebasePlan":{"scope":"PARENTS","steps":[]}}`)
						} else {
							fmt.Fprint(w, `{"project":"app","selected":"APP-2","scope":"PARENTS","steps":[]}`)
						}
					} else {
						repo.conflicts(w, scope, name, "hidden1")
					}
				case "resolve-pull-request-rebase-conflicts":
					if q.Get("reference") != "APP-2" || q.Get("conflictingReference") != "APP-2" || q.Get("scope") != string(scope) || q.Has("selected") {
						t.Errorf("unexpected resolution query %s", r.URL)
					}
					var body struct {
						Resolutions []answer
					}
					posts++
					decoder := json.NewDecoder(r.Body)
					decoder.DisallowUnknownFields()
					if err := decoder.Decode(&body); err != nil || len(body.Resolutions) != posts {
						t.Errorf("bad body %v %v", body, err)
					}
					for i, a := range body.Resolutions {
						if a.Token != fmt.Sprintf("hidden%d", i+1) || len(a.Files) != 3 || a.Files["delete"] != nil || a.Files["script"].Mode != 0100755 || a.Files["script"].Content == nil || string(a.Files["shared"].Content) != "edited\n" {
							t.Errorf("bad answer %v", a)
						}
					}
					if posts == 1 {
						repo.conflicts(w, scope, name, "hidden2")
						return
					}
					fmt.Fprintf(w, `{"reference":"APP-2","sourceBranch":"api","sourceHead":"%s","targetBranch":"core","targetHead":"%s","status":"COMPLETED","newHead":"%s"}`, repo.head, repo.head, repo.head)
				case "get-pull-request":
					if scope != single || posts != 2 {
						t.Errorf("unexpected detail %s", r.URL)
					}
					repo.detail(w)
				case "get-pull-request-stack":
					if scope == single || posts != 2 {
						t.Errorf("unexpected stack %s", r.URL)
					}
					repo.snapshot(w)
				default:
					t.Errorf("unexpected %s", r.URL)
				}
			})
			args := []string{"2", "--json"}
			if scope == parents {
				args = append(args, "--parents")
			}
			out, log, err := runTestCommand(t, repo.dir, prRebaseCmd, args...)
			if err == nil || !strings.Contains(err.Error(), "paused at") || strings.Contains(out, "hidden") || strings.Contains(out, "Y2xlYW4") || !strings.Contains(out, `"reason":"CONFLICT"`) {
				t.Fatalf("%s %s %v", out, log, err)
			}
			assertTestGitOutput(t, repo.dir, "", "branch", "--show-current")
			assertTestGitOutput(t, repo.dir, repo.base, "rev-parse", "main")
			if data := runTestGit(t, repo.dir, "ls-files", "-u", "shared"); strings.Count(data, "shared") != 3 {
				t.Fatal(data)
			}
			if _, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "--continue"); err == nil || !strings.Contains(err.Error(), "markers") {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				editResolution(t, repo.dir)
				out, log, err = runTestCommand(t, repo.dir, prRebaseCmd, "--continue", "--json")
				if i == 1 {
					if err == nil || !strings.Contains(err.Error(), "paused at") || !strings.Contains(out, "CONFLICTS") {
						t.Fatalf("%s %s %v", out, log, err)
					}
				} else if err != nil || !strings.Contains(out, "completedResolution") || !strings.Contains(out, `"sync":`) || strings.Contains(out, "hidden") {
					t.Fatalf("%s %s %v", out, log, err)
				}
			}
			if posts != 2 || scope == single && plans != 1 || scope == parents && plans != 2 {
				t.Fatalf("posts=%d plans=%d", posts, plans)
			}
			assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
			assertTestGitOutput(t, repo.dir, "", "status", "--porcelain")
		})
	}
}

func TestResolutionAbortAndStale(t *testing.T) {
	var repo testStackRepo
	posts := 0
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		switch name {
		case "get-pull-request-rebase-plan", "rebase-pull-request":
			repo.conflicts(w, parents, name, "secret")
		case "resolve-pull-request-rebase-conflicts":
			posts++
			http.Error(w, `{"code":"STALE_REBASE_SCOPE"}`, 409)
		case "get-pull-request":
			fmt.Fprintf(w, `{"sourceProject":"app","targetProject":"app","sourceBranch":"api","targetBranch":"main","status":"OPEN","headCommitHash":"%s","targetHeadCommitHash":"%s"}`, repo.head, repo.base)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	dir := filepath.Join(t.TempDir(), "linked")
	runTestGit(t, repo.dir, "worktree", "add", "--detach", dir, "main")
	if _, _, err := runTestCommand(t, dir, prRebaseCmd, "2", "--parents"); err == nil || !strings.Contains(err.Error(), "paused at") {
		t.Fatal(err)
	}
	editResolution(t, dir)
	for _, want := range []string{"STALE_REBASE_SCOPE", "tips changed"} {
		if _, _, err := runTestCommand(t, dir, prRebaseCmd, "--continue"); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
	if posts != 1 {
		t.Fatal(posts)
	}
	config = nil
	if _, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "--abort"); err == nil {
		t.Fatal("aborted wrong worktree")
	}
	other := filepath.Join(dir, "other")
	writeTestFile(t, other, "my edits")
	if _, _, err := runTestCommand(t, dir, prRebaseCmd, "--abort"); err == nil || !strings.Contains(err.Error(), "unrelated") {
		t.Fatal(err)
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	out, _, err := runTestCommand(t, dir, prRebaseCmd, "--abort", "--json")
	if err != nil || !strings.Contains(out, "ABORTED") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, dir, repo.base, "rev-parse", "HEAD")
	assertTestGitOutput(t, dir, "", "branch", "--show-current")
	assertTestGitOutput(t, dir, "", "status", "--porcelain")
}

func TestResolutionPathSafety(t *testing.T) {
	dir := t.TempDir()
	r := stackRepo{dir: dir}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"../outside", "/absolute", "file/../file", "a/.Git/config", "link/sub", "link", `C:\file`, ".git/HEAD"} {
		if _, err := r.resolutionPath(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestRebaseNoCheckoutReportsPartialResults(t *testing.T) {
	setupTestGitEnvironment(t)
	stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-rebase-plan":
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"secret","rebasePlan":{"scope":"ENTIRE_STACK","steps":[
			{"reference":"APP-1","source":"core","target":"main","sourceTip":"a","targetTip":"b"},
			{"reference":"APP-2","source":"api","target":"core","sourceTip":"c","targetTip":"a"},
			{"reference":"APP-3","source":"web","target":"api","sourceTip":"d","targetTip":"c"}]}}`)
		case "rebase-pull-request":
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","scope":"ENTIRE_STACK","steps":[
			{"reference":"APP-1","source":"core","target":"main","status":"updated","oldHead":"a","newHead":"e"},
			{"reference":"APP-2","source":"api","target":"core","status":"failed","oldHead":"c","newHead":null,"reason":"CONFLICT"},
			{"reference":"APP-3","source":"web","target":"api","status":"skipped","oldHead":"d","newHead":null,"reason":"BLOCKED_BY_PARENT","blockingParent":"APP-2"}],
			"pendingResolution":{"status":"CONFLICTS","reference":"APP-2","sourceBranch":"api","targetBranch":"core","sourceHead":"c","targetHead":"e","conflict":{"token":"hidden","commit":"f","files":{"shared":{"ours":{"mode":33188,"content":"YQo="}}}}}}`)
		default:
			t.Errorf("unexpected operation %s", r.URL)
		}
	})
	out, _, err := runTestCommand(t, t.TempDir(), prRebaseCmd, "APP-2", "--all", "--ignore-local-changes", "--json")
	if err == nil || !strings.Contains(err.Error(), "tod pr rebase APP-2 --all --ignore-local-changes") || strings.Contains(out, "secret") || strings.Contains(out, "hidden") || strings.Contains(out, "YQo=") || strings.Contains(out, "sync") {
		t.Fatal(out, err)
	}
	for _, key := range []string{`"newHead":"e"`, `"newHead":null`, `"blockingParent":"APP-2"`, `"pendingResolution":`, `"targetHead":"e"`} {
		if !strings.Contains(out, key) {
			t.Fatal(out)
		}
	}
}

func TestContinuationPreservesNewLocalCommits(t *testing.T) {
	var repo testStackRepo
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		switch name {
		case "get-pull-request-rebase-plan", "rebase-pull-request":
			repo.conflicts(w, single, name, "secret")
		case "resolve-pull-request-rebase-conflicts":
			fmt.Fprintf(w, `{"reference":"APP-2","sourceBranch":"api","sourceHead":"%s","targetBranch":"core","targetHead":"%s","status":"COMPLETED","newHead":"%s"}`, repo.head, repo.head, repo.head)
		case "get-pull-request":
			repo.detail(w)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "--track", "origin/api")
	if _, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "2"); err == nil || !strings.Contains(err.Error(), "paused at") {
		t.Fatal(err)
	}
	editResolution(t, repo.dir)
	local := runTestGit(t, repo.dir, "commit-tree", "-m", "local commit", "-p", repo.head, "HEAD^{tree}")
	runTestGit(t, repo.dir, "update-ref", "refs/heads/api", local, repo.head)
	out, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "--continue", "--json")
	if err != nil || strings.Contains(out, `"preflight"`) || !strings.Contains(out, `"completedResolution"`) || !strings.Contains(out, `"action":"ahead"`) {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, "api", "branch", "--show-current")
	assertTestGitOutput(t, repo.dir, local, "rev-parse", "HEAD")
}

func TestParentPublicationThenBlockedReplan(t *testing.T) {
	var repo testStackRepo
	published := false
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		q := r.URL.Query()
		if name == "get-pull-request" {
			repo.detail(w)
			return
		}
		if q.Get("scope") != "PARENTS" {
			t.Errorf("lost original scope on %s", r.URL)
		}
		switch name {
		case "get-pull-request-rebase-plan":
			if published {
				if q.Get("reference") != "APP-2" {
					t.Errorf("lost selection on %s", r.URL)
				}
				repo.conflicts(w, parents, name, "")
			} else {
				fmt.Fprintf(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"first","rebasePlan":{"scope":"PARENTS","steps":[{"reference":"APP-1","source":"core","target":"main","sourceTip":"%s","targetTip":"%s"}]}}`, repo.head, repo.base)
			}
		case "rebase-pull-request":
			if published {
				t.Error("submitted blocked follow-up")
			}
			fmt.Fprintf(w, `{"project":"app","selected":"APP-2","scope":"PARENTS","steps":[{"reference":"APP-1","source":"core","target":"main","oldHead":"%s","newHead":null,"status":"failed","reason":"CONFLICT"}],"pendingResolution":{"reference":"APP-1","sourceBranch":"core","targetBranch":"main","sourceHead":"%s","targetHead":"%s","status":"CONFLICTS","conflict":{"token":"one","commit":"%s","files":{"shared":{"ours":{"mode":33188,"content":"YQo="},"theirs":{"mode":33188,"content":"Ygo="}}}}}}`, repo.head, repo.head, repo.base, repo.head)
		case "resolve-pull-request-rebase-conflicts":
			if q.Get("reference") != "APP-2" || q.Get("conflictingReference") != "APP-1" || q.Has("selected") || published {
				t.Errorf("bad resolution %s", r.URL)
			}
			published = true
			fmt.Fprintf(w, `{"reference":"APP-1","sourceBranch":"core","targetBranch":"main","sourceHead":"%s","targetHead":"%s","status":"COMPLETED","newHead":"%s"}`, repo.head, repo.base, repo.head)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "--track", "origin/api")
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "ahead")
	commitTestRepository(t, repo.dir, "unpublished api")
	runTestGit(t, repo.dir, "switch", "main")
	out, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "2", "--parents")
	if err == nil || !strings.Contains(err.Error(), "paused at APP-1") || !strings.Contains(out, "Conflict on APP-1") || !strings.Contains(out, "tod pr rebase --continue") {
		t.Fatal(out, err)
	}
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "resolved\n")
	out, _, err = runTestCommand(t, repo.dir, prRebaseCmd, "--continue", "--json")
	if !published || err == nil || !strings.Contains(err.Error(), "tod pr rebase APP-2 --parents") ||
		!strings.Contains(out, `"completedResolution":{"reference":"APP-1"`) || !strings.Contains(out, `"status":"blocked"`) || strings.Contains(out, `"sync"`) {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
	if _, _, err = runTestCommand(t, repo.dir, prRebaseCmd, "--continue"); err == nil || !strings.Contains(err.Error(), "no saved resolution") {
		t.Fatal(err)
	}
}
