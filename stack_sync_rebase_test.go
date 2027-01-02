package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rewrittenPR(t *testing.T) testStackRepo {
	t.Helper()
	var repo testStackRepo
	var old string
	repo = makeStackRepo(t, func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "get-pull-request-stack":
			repo.snapshot(w)
		case "get-pull-request":
			fmt.Fprintf(w, `{"reference":"APP-2","status":"OPEN","sourceBranch":"api","targetBranch":"core","sourceProject":"app","targetProject":"app","headCommitHash":"%s","targetHeadCommitHash":"%s","updates":[{"headCommitHash":"%s"},{"headCommitHash":"%s"},{"headCommitHash":"%s"}]}`, repo.head, repo.head, repo.base, old, repo.head)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	runTestGit(t, repo.dir, "switch", "-c", "api")
	runTestGit(t, repo.dir, "branch", "--set-upstream-to=origin/api")
	// Replaying this published commit would conflict with the new head.
	writeTestFile(t, filepath.Join(repo.dir, "shared"), "old api\n")
	commitTestRepository(t, repo.dir, "published")
	old = runTestGit(t, repo.dir, "rev-parse", "HEAD")
	return repo
}

func TestSyncRebaseLocal(t *testing.T) {
	for _, current := range []bool{true, false} {
		t.Run(fmt.Sprintf("current=%t", current), func(t *testing.T) {
			repo := rewrittenPR(t)
			dir := repo.dir
			runTestGit(t, dir, "config", "rebase.updateRefs", "true")
			runTestGit(t, dir, "config", "rebase.autoStash", "true")
			writeTestFile(t, filepath.Join(dir, "local"), "one")
			commitTestRepository(t, dir, "first")
			other := runTestGit(t, dir, "rev-parse", "HEAD")
			runTestGit(t, dir, "branch", "other")
			writeTestFile(t, filepath.Join(dir, "local"), "two")
			commitTestRepository(t, dir, "second")
			old := runTestGit(t, dir, "rev-parse", "HEAD")
			out, _, err := runTestCommand(t, dir, prSyncCmd, "2")
			if err == nil || !strings.Contains(out, "blocked") {
				t.Fatal(out, err)
			}
			if !current {
				runTestGit(t, dir, "switch", "--detach", "main")
				runTestGit(t, dir, "branch", "core", "main")
				runTestGit(t, dir, "branch", "--set-upstream-to=origin/core", "core")
			}
			writeTestFile(t, filepath.Join(dir, "shared"), "uncommitted")
			if current {
				out, _, err = runTestCommand(t, dir, prSyncCmd, "2", "--rebase-local")
				if err == nil || !strings.Contains(out, "uncommitted changes") {
					t.Fatal(out, err)
				}
				assertTestGitOutput(t, dir, old, "rev-parse", "api")
				assertTestGitOutput(t, dir, "", "stash", "list")
				runTestGit(t, dir, "restore", "shared")
			}
			out, _, err = runTestCommand(t, dir, prSyncCmd, "2", "--parents", "--rebase-local", "--json")
			tip := runTestGit(t, dir, "rev-parse", "api")
			if err != nil || !strings.Contains(out, `"action":"rebased"`) || !strings.Contains(out, `"newHead":"`+tip+`"`) {
				t.Fatal(out, err)
			}
			assertTestGitOutput(t, dir, "second\nfirst", "log", "--format=%s", "origin/api..api")
			assertTestGitOutput(t, dir, repo.head, "rev-parse", "api~2")
			assertTestGitOutput(t, dir, "two", "show", "api:local")
			assertTestGitOutput(t, dir, old, "rev-parse", "api@{1}")
			assertTestGitOutput(t, dir, other, "rev-parse", "other")
			assertTestGitOutput(t, repo.bare, repo.head, "rev-parse", "api")
			if current {
				assertTestGitOutput(t, dir, "api", "branch", "--show-current")
				assertTestGitOutput(t, dir, "", "status", "--porcelain")
			} else {
				assertTestGitOutput(t, dir, repo.head, "rev-parse", "core")
				assertTestGitOutput(t, dir, repo.base, "rev-parse", "HEAD")
				assertTestGitOutput(t, dir, "M shared", "status", "--porcelain")
				if strings.Contains(runTestGit(t, dir, "worktree", "list"), "tod-rebase-") {
					t.Fatal("temporary worktree was not removed")
				}
			}
			out, _, err = runTestCommand(t, dir, prSyncCmd, "2", "--rebase-local")
			if err != nil || !strings.Contains(out, "ahead") {
				t.Fatal(out, err)
			}
			assertTestGitOutput(t, dir, tip, "rev-parse", "api")
		})
	}
}

func TestSyncRebaseLocalConflict(t *testing.T) {
	for _, current := range []bool{true, false} {
		t.Run(fmt.Sprintf("current=%t", current), func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			t.Setenv("TMP", tmp)
			repo := rewrittenPR(t)
			dir := repo.dir
			writeTestFile(t, filepath.Join(dir, "shared"), "unpublished\n")
			commitTestRepository(t, dir, "conflict")
			old := runTestGit(t, dir, "rev-parse", "HEAD")
			if !current {
				runTestGit(t, dir, "switch", "main")
			}
			out, _, err := runTestCommand(t, dir, prSyncCmd, "2", "--rebase-local")
			if err == nil || !strings.Contains(out, "git rebase --continue") || !strings.Contains(out, "git rebase --abort") {
				t.Fatal(out, err)
			}
			assertTestGitOutput(t, dir, old, "rev-parse", "api")
			if current {
				assertTestGitOutput(t, dir, "UU shared", "status", "--porcelain")
				writeTestFile(t, filepath.Join(dir, "shared"), "resolved\n")
				runTestGit(t, dir, "add", "shared")
				runTestGit(t, dir, "-c", "core.editor=true", "rebase", "--continue")
				assertTestGitOutput(t, dir, repo.head, "rev-parse", "api^")
				assertTestGitOutput(t, dir, "api", "branch", "--show-current")
			} else {
				paths, err := filepath.Glob(filepath.Join(tmp, "tod-rebase-*"))
				if err != nil || len(paths) != 1 || !strings.Contains(out, paths[0]) {
					t.Fatal(out, paths, err)
				}
				assertTestGitOutput(t, dir, "main", "branch", "--show-current")
				assertTestGitOutput(t, paths[0], "UU shared", "status", "--porcelain")
				runTestGit(t, paths[0], "rebase", "--abort")
				runTestGit(t, dir, "worktree", "remove", paths[0])
				assertTestGitOutput(t, dir, old, "rev-parse", "api")
			}
		})
	}
}

func TestSyncRebaseLocalRejectsMerge(t *testing.T) {
	repo := rewrittenPR(t)
	dir := repo.dir
	merge := runTestGit(t, dir, "commit-tree", "-p", "HEAD", "-p", "main", "-m", "merge", "HEAD^{tree}")
	runTestGit(t, dir, "update-ref", "HEAD", merge)
	out, _, err := runTestCommand(t, dir, prSyncCmd, "2", "--rebase-local")
	if err == nil || !strings.Contains(out, "local merge") {
		t.Fatal(out, err)
	}
	assertTestGitOutput(t, dir, merge, "rev-parse", "HEAD")
}

func TestSyncRebaseLocalPreservesIgnoredFiles(t *testing.T) {
	repo := rewrittenPR(t)
	dir := repo.dir
	path := filepath.Join(dir, "ignored")
	writeTestFile(t, path, "tracked")
	runTestGit(t, dir, "add", "-f", "ignored")
	commitTestRepository(t, dir, "add temporarily")
	runTestGit(t, dir, "rm", "ignored")
	commitTestRepository(t, dir, "remove")
	writeTestFile(t, path, "preserve")
	out, _, err := runTestCommand(t, dir, prSyncCmd, "2", "--rebase-local")
	if err == nil || !strings.Contains(out, "ignored path") {
		t.Fatal(out, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "preserve" {
		t.Fatal(string(data), err)
	}
}
