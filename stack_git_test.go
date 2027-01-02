package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRebasePreflight(t *testing.T) {
	var repo testStackRepo
	posts := 0
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-rebase-plan":
			repo.conflicts(w, single, "get-pull-request-rebase-plan", "")
		case "get-pull-request":
			repo.detail(w)
		case "rebase-pull-request":
			posts++
			fmt.Fprintf(w, `{"project":"app","selected":"APP-2","scope":"SINGLE","steps":[{"reference":"APP-2","source":"api","target":"core","oldHead":"%s","newHead":"%s","status":"unchanged"}]}`, repo.head, repo.head)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "--track", "origin/api")
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "ahead")
	commitTestRepository(t, repo.dir, "local work")
	ahead := runTestGit(t, repo.dir, "rev-parse", "HEAD")
	runTestGit(t, repo.dir, "switch", "main")
	// A tracking ref alone cannot establish that a commit was published.
	runTestGit(t, repo.dir, "update-ref", "refs/remotes/origin/api", ahead)
	out, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "2", "--json")
	if err == nil || !strings.Contains(err.Error(), "tod pr rebase APP-2 --ignore-local-changes") ||
		!strings.Contains(out, `"reason":"ahead"`) || !strings.Contains(out, `"steps":[]`) || posts != 0 {
		t.Fatal(out, err)
	}
	out, _, err = runTestCommand(t, repo.dir, prRebaseCmd, "2", "--dry-run", "--json")
	if err != nil || !strings.Contains(out, `"status":"blocked"`) || !strings.Contains(out, `"targetTip"`) || posts != 0 {
		t.Fatal(out, err)
	}
	out, _, err = runTestCommand(t, repo.dir, prRebaseCmd, "2")
	if err == nil || !strings.Contains(out, "api  ahead") || strings.Contains(out, "up to date") || posts != 0 {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, ahead, "rev-parse", "origin/api")
	out, log, err := runTestCommand(t, repo.dir, prRebaseCmd, "2", "--ignore-local-changes", "--json")
	if err != nil || !strings.Contains(log, "Warning") || !strings.Contains(out, `"status":"ignored"`) || !strings.Contains(out, `"action":"ahead"`) || posts != 1 {
		t.Fatal(out, log, err)
	}
	assertTestGitOutput(t, repo.dir, ahead, "rev-parse", "api")
	assertTestGitOutput(t, repo.dir, repo.head, "rev-parse", "origin/api")
	assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
}

func TestEmptyRebaseRefreshesCurrentBranch(t *testing.T) {
	var repo testStackRepo
	target := ""
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-rebase-plan":
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"empty","rebasePlan":{"scope":"SINGLE","steps":[]}}`)
		case "rebase-pull-request":
			fmt.Fprint(w, `{"project":"app","selected":"APP-2","scope":"SINGLE","steps":[]}`)
		case "get-pull-request":
			fmt.Fprintf(w, `{"status":"OPEN","sourceProject":"app","targetProject":"app","sourceBranch":"api","targetBranch":"core","headCommitHash":"%s","targetHeadCommitHash":"%s","updates":[{"headCommitHash":"%s","targetHeadCommitHash":"%s"}]}`, repo.head, target, repo.head, repo.base)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "-c", "api")
	runTestGit(t, repo.dir, "branch", "--set-upstream-to=origin/api")
	target = repo.base
	out, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "2", "--json")
	if err == nil || !strings.Contains(err.Error(), "server rebase succeeded") || !strings.Contains(out, "remote core changed") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, repo.base, "rev-parse", "api")
	target = repo.head
	out, _, err = runTestCommand(t, repo.dir, prRebaseCmd, "2")
	if err != nil || !strings.Contains(out, "APP-2 already up to date") || !strings.Contains(out, "api  fast-forwarded") || !strings.Contains(out, "On branch api") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, repo.head, "rev-parse", "api")
	assertTestGitOutput(t, repo.dir, repo.base, "rev-parse", "main")
	assertTestGitOutput(t, repo.dir, "", "status", "--porcelain")
}

func TestSyncRewriteNeedsProof(t *testing.T) {
	var repo testStackRepo
	var published string
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request":
			fmt.Fprintf(w, `{"reference":"app#2","status":"OPEN","sourceBranch":"api","targetBranch":"core","sourceProject":"app","targetProject":"app","headCommitHash":"%s","targetHeadCommitHash":"%s","updates":[{"headCommitHash":"%s"},{"headCommitHash":"%s"}]}`, repo.head, repo.head, published, repo.head)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "-c", "api")
	runTestGit(t, repo.dir, "branch", "--set-upstream-to=origin/api")
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "old api")
	commitTestRepository(t, repo.dir, "diverged")
	old := runTestGit(t, repo.dir, "rev-parse", "api")
	out, _, err := runTestCommand(t, repo.dir, prSyncCmd, "2")
	if err == nil || !strings.Contains(out, "divergent") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, old, "rev-parse", "api")
	out, _, err = runTestCommand(t, repo.dir, prSyncCmd, "2", "--rebase-local")
	if err == nil || !strings.Contains(out, "no verified published head") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, old, "rev-parse", "api")
	published = old
	out, _, err = runTestCommand(t, repo.dir, prSyncCmd, "2", "--json")
	if err != nil || !strings.Contains(out, `"action":"refreshed"`) || !strings.Contains(out, old) {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, old, "rev-parse", "api@{1}")
	assertTestGitOutput(t, repo.dir, repo.head, "rev-parse", "HEAD")
	assertTestGitOutput(t, repo.dir, "", "status", "--porcelain")
}

func TestResolutionBlockedByIgnoredFile(t *testing.T) {
	var repo testStackRepo
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		repo.conflicts(w, single, filepath.Base(r.URL.Path), "secret")
	})
	runTestGit(t, repo.dir, "config", "core.excludesfile", filepath.Join(repo.dir, ".git", "info", "exclude"))
	writeTestFile(t, filepath.Join(repo.dir, ".git", "info", "exclude"), "script\n")
	writeTestFile(t, filepath.Join(repo.dir, "script"), "keep")
	out, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "2")
	if err == nil || !strings.Contains(err.Error(), "ignored path") || !strings.Contains(err.Error(), "tod pr rebase APP-2") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, repo.dir, "main", "branch", "--show-current")
	if data, err := os.ReadFile(filepath.Join(repo.dir, "script")); err != nil || string(data) != "keep" {
		t.Fatal(err, string(data))
	}
	if _, err := os.Stat(filepath.Join(repo.dir, ".git", "tod-resolution.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestMergeLocalSuggestions(t *testing.T) {
	var repo testStackRepo
	merged := false
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request":
			if !merged {
				fmt.Fprint(w, `{"status":"OPEN","sourceProject":"app","targetProject":"app","stack":{"mergePath":["APP-1","APP-2"],"remaining":["APP-3","APP-4"]},"mergePlanToken":"unreviewed"}`)
				return
			}
			branch := map[string]string{"APP-1": "core", "APP-2": "api", "APP-3": "web", "APP-4": "cli"}[q.Get("reference")]
			status := "MERGED"
			if branch == "web" || branch == "cli" {
				status = "OPEN"
			}
			fmt.Fprintf(w, `{"status":"%s","sourceProject":"app","targetProject":"app","sourceBranch":"%s","headCommitHash":"%s"}`, status, branch, repo.head)
		case "merge-pull-request":
			if merged || q.Get("mergePlanToken") != "reviewed" || q.Get("reference") != "app#2" || q.Has("currentProject") {
				t.Errorf("unexpected merge %s", r.URL)
			}
			merged = true
			fmt.Fprint(w, `{"reference":"APP-2","rebaseErrors":[{"reference":"APP-3","source":"web","target":"main","reason":"CONFLICT","message":"Replay conflict"}]}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "branch", "--track", "api", "origin/api")
	runTestGit(t, repo.dir, "branch", "--track", "core", "origin/core")
	runTestGit(t, repo.dir, "branch", "web")
	runTestGit(t, repo.bare, "update-ref", "-d", "refs/heads/api")
	before := runTestGit(t, repo.dir, "show-ref")
	_, log, err := runTestCommand(t, repo.dir, prMergeCmd, "2", "reviewed")
	for _, part := range []string{"Merge succeeded", "tod pr rebase APP-3", "tod pr sync 3", "git branch -d -- api"} {
		if err != nil || !strings.Contains(log, part) || strings.Contains(log, "git branch -d -- core") || strings.Contains(log, "pr sync 4") {
			t.Fatal(log, err)
		}
	}
	assertTestGitOutput(t, repo.dir, before, "show-ref")
}

func TestIgnoredCheckoutObstruction(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := createTestRepository(t, filepath.Join(t.TempDir(), "repo"), map[string]string{".gitignore": "ignored\n"})
	base := runTestGit(t, dir, "rev-parse", "HEAD")
	writeTestFile(t, filepath.Join(dir, "ignored"), "tracked")
	runTestGit(t, dir, "add", "-f", "ignored")
	commitTestRepository(t, dir, "add ignored file")
	tip := runTestGit(t, dir, "rev-parse", "HEAD")
	runTestGit(t, dir, "switch", "--detach", base)
	writeTestFile(t, filepath.Join(dir, "ignored"), "my local file")
	r, err := localRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.safeCheckout(tip); err == nil || !strings.Contains(err.Error(), "ignored") {
		t.Fatal(err)
	}
}

func TestRecheckAbsentSourceAndCollectBlockers(t *testing.T) {
	var repo testStackRepo
	reads := 0
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-rebase-plan":
			fmt.Fprintf(w, `{"project":"app","selected":"APP-2","rebasePlanToken":"opaque","rebasePlan":{"scope":"ENTIRE_STACK","steps":[
			{"reference":"APP-1","source":"core","target":"main","sourceTip":"%s","targetTip":"%s"},
			{"reference":"APP-2","source":"api","target":"core","sourceTip":"%s","targetTip":"%s"}]}}`, repo.head, repo.base, repo.head, repo.head)
		case "get-pull-request":
			reads++
			if reads == 1 {
				// The first source was absent at preflight. A local branch
				// appears while the second PR's published heads are being read.
				runTestGit(t, repo.dir, "branch", "core", "local")
			}
			if r.URL.Query().Get("reference") == "APP-1" {
				fmt.Fprintf(w, `{"status":"OPEN","sourceBranch":"core","targetBranch":"main","sourceProject":"app","targetProject":"app","headCommitHash":"%s","targetHeadCommitHash":"%s"}`, repo.head, repo.base)
			} else {
				repo.detail(w)
			}
		default:
			t.Errorf("unexpected call %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "-c", "local", "origin/core")
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "unpublished")
	commitTestRepository(t, repo.dir, "unpublished")
	runTestGit(t, repo.dir, "switch", "-c", "api", "main")
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "diverged")
	commitTestRepository(t, repo.dir, "diverged")
	out, _, err := runTestCommand(t, repo.dir, prRebaseCmd, "2", "--all", "--json")
	if err == nil || !strings.Contains(err.Error(), "--all --ignore-local-changes") || !strings.Contains(out, "unverified_divergence") || !strings.Contains(out, `"reason":"ahead"`) {
		t.Fatal(out, err)
	}
}

func TestMergeConflictGuidance(t *testing.T) {
	setupTestGitEnvironment(t)
	dir := t.TempDir()
	for _, ancestor := range []bool{false, true} {
		stackServer(t, "", func(w http.ResponseWriter, r *http.Request) {
			switch filepath.Base(r.URL.Path) {
			case "merge-pull-request":
				http.Error(w, "Merge blocked", 406)
			case "get-pull-request":
				if ancestor && r.URL.Query().Get("reference") == "APP-2" {
					fmt.Fprint(w, `{"status":"OPEN","sourceProject":"app","targetProject":"app","sourceBranch":"api","targetBranch":"core","stack":{"blockingAncestor":"APP-1","mergePath":["APP-1","APP-2"]}}`)
				} else {
					fmt.Fprint(w, `{"status":"OPEN","sourceProject":"app","targetProject":"app","sourceBranch":"core","targetBranch":"main","hasMergeConflicts":true}`)
				}
			default:
				t.Errorf("unexpected operation %s", r.URL)
			}
		})
		want := "tod pr rebase APP-2"
		if ancestor {
			want = "tod pr rebase APP-2 --parents --dry-run"
		}
		_, log, err := runTestCommand(t, dir, prMergeCmd, "APP-2", "reviewed")
		if err == nil || !strings.Contains(log, want) || !strings.Contains(log, "core → main") || ancestor && !strings.Contains(log, "rewrite ancestor") {
			t.Fatal(log, err)
		}
	}
}
