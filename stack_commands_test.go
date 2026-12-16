package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

type stackFixture struct {
	t   *testing.T
	dir string
}

func newStackFixture(t *testing.T) stackFixture {
	t.Helper()
	setupTestGitEnvironment(t)
	// All stack commands must work through Cobra without OneDev configuration.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := createTestRepository(t, filepath.Join(t.TempDir(), "repo"), map[string]string{"base": "base\n", ".gitignore": "*.ignored\n"})
	runTestGit(t, dir, "branch", "-M", "main")
	return stackFixture{t, dir}
}

func (f stackFixture) git(args ...string) string {
	f.t.Helper()
	return runTestGit(f.t, f.dir, args...)
}
func (f stackFixture) commit(file, content string) string {
	f.t.Helper()
	writeTestFile(f.t, filepath.Join(f.dir, file), content)
	commitTestRepository(f.t, f.dir, "change "+file)
	return f.git("rev-parse", "HEAD")
}
func (f stackFixture) call(args ...string) (string, error) {
	root := &cobra.Command{Use: "tod", SilenceUsage: true, SilenceErrors: true, PersistentPreRunE: rootCmd.PersistentPreRunE}
	root.AddCommand(newStackCommand())
	root.SetArgs(append([]string{"stack", "--working-dir", f.dir}, args...))
	var output bytes.Buffer
	root.SetOut(&output)
	_, err := root.ExecuteC()
	return output.String(), err
}
func (f stackFixture) ok(args ...string) string {
	f.t.Helper()
	out, err := f.call(args...)
	if err != nil {
		f.t.Fatalf("stack %v: %v", args, err)
	}
	return out
}
func (f stackFixture) fails(want string, args ...string) string {
	f.t.Helper()
	_, err := f.call(args...)
	if err == nil || !strings.Contains(err.Error(), want) {
		f.t.Fatalf("stack %v: expected %q in error, got %v", args, want, err)
	}
	return err.Error()
}
func (f stackFixture) assert(want string, args ...string) {
	f.t.Helper()
	assertTestGitOutput(f.t, f.dir, want, args...)
}
func (f stackFixture) linked(name string) stackFixture {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), "linked worktree")
	f.git("worktree", "add", "--quiet", path, name)
	return stackFixture{f.t, path}
}

func (f stackFixture) start(branch string) {
	f.t.Helper()
	f.ok("trunk", "add", "main")
	f.ok("add", branch, "--parent", "main")
}

func TestStackRegistration(t *testing.T) {
	f := newStackFixture(t)
	f.fails(`unknown command "sync" for "tod stack"`, "sync")
	f.fails(`unknown command "init" for "tod stack"`, "init", "api")
	f.fails("tod stack trunk add main", "add", "api")
	f.fails("missing", "trunk", "add", "main", "missing")
	if got := f.ok("trunk", "list"); got != "" {
		t.Fatal(got)
	}
	f.git("branch", "z-root")
	f.ok("trunk", "add", "z-root", "main")
	if got := f.ok("trunk", "list"); got != "main\nz-root\n" {
		t.Fatal(got)
	}
	f.ok("add", "core")
	f.ok("add", "api")
	f.assert("api", "branch", "--show-current")
	f.ok("add", "api")
	f.ok("add", "cli", "--parent", "core")
	f.ok("add", "z-child", "--parent", "z-root")
	if got := f.ok("list"); got != "  main\n    core\n      api\n      cli\n\n  z-root\n*   z-child\n" {
		t.Fatal(got)
	}
	f.ok("trunk", "remove", "z-root")
	f.fails("does not belong to a stack", "view", "z-child")
	f.fails("tod stack trunk add z-root", "add", "z-child", "--parent", "z-root")
	f.ok("trunk", "add", "z-root")
	f.ok("add", "z-child", "--parent", "z-root")
	f.fails("different relationship", "add", "core", "--parent", "api")
	f.fails("cycle", "add", "main", "--parent", "api")
	f.git("checkout", "--detach")
	f.ok("list")
	f.fails("detached HEAD", "view")
	if got := f.ok("show", "cli"); got != "  main\n    core\n      api\n      cli\n" {
		t.Fatal(got)
	}
	f.ok("unstack", "api")
	if got := f.ok("list"); got != "  z-root\n    z-child\n" {
		t.Fatal(got)
	}
	f.assert("refs/heads/api", "rev-parse", "--symbolic-full-name", "api")
	f.fails("stack layer with a parent", "remove", "z-root")
	f.ok("remove", "z-child")
	if got := f.ok("list"); got != "" {
		t.Fatal(got)
	}
	f.assert("refs/heads/z-child", "rev-parse", "--symbolic-full-name", "z-child")
}

func TestStackTrunkBoundaries(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	f.commit("core", "core work")
	f.ok("add", "api")
	f.commit("api", "api work")
	f.ok("add", "web")
	web := f.commit("web", "web work")
	f.ok("add", "cli", "--parent", "api")
	cli := f.commit("cli", "cli work")
	api := f.linked("api")
	api.ok("trunk", "add", "api")
	if got := f.ok("trunk", "list"); got != "api\nmain\n" {
		t.Fatal(got)
	}
	if got := f.ok("list"); got != "  api\n*   cli\n\n  main\n    core\n      api\n\n  api\n    web\n" {
		t.Fatal(got)
	}
	if got := api.ok("view"); got != "  main\n    core\n*     api\n" {
		t.Fatal(got)
	}
	if got := api.ok("view", "web"); got != "* api\n    web\n" {
		t.Fatal(got)
	}

	f.git("switch", "main")
	main := f.commit("base", "new base")
	f.ok("rebase")
	f.assert(main, "rev-parse", "core^")
	api.assert(f.git("rev-parse", "core"), "rev-parse", "HEAD^")
	f.assert(web, "rev-parse", "web")
	f.assert(cli, "rev-parse", "cli")
	f.ok("rebase", "web", "--downstack")
	f.assert(api.git("rev-parse", "HEAD"), "rev-parse", "web^")
	f.assert(cli, "rev-parse", "cli")

	branches := f.git("show-ref", "--heads")
	api.ok("trunk", "remove", "api")
	if got := f.ok("list"); got != "* main\n    core\n      api\n" {
		t.Fatal(got)
	}
	f.assert(branches, "show-ref", "--heads")
	f.fails("does not belong to a stack", "view", "web")
	f.fails("does not belong to a stack", "rebase", "cli")
	f.ok("rebase")
	f.assert(cli, "rev-parse", "cli")

	f.ok("add", "sibling", "--parent", "main")
	f.git("switch", "main")
	f.fails("select one of core, sibling", "rebase")
	f.ok("trunk", "remove", "main")
	if got := f.ok("list"); got != "" {
		t.Fatal(got)
	}
	f.fails("does not belong to a stack", "rebase")
	f.fails("tod stack trunk add api", "add", "new", "--parent", "api")
	f.assert("", "branch", "--list", "new")
	f.assert("", "for-each-ref", "--format=%(refname)", "refs/tod/stack/objects/")
}

func TestStackRemoveTrunksPreservesOtherBoundaries(t *testing.T) {
	for _, test := range []struct {
		name   string
		remove []string
		stacks string
	}{
		{"root", []string{"main"}, "  api\n    cli\n\n  web\n    page\n\n  api\n    web\n"},
		{"intermediate", []string{"api"}, "* main\n    core\n      api\n\n  web\n    page\n\n* main\n    sibling\n"},
		{"root first", []string{"main", "api"}, "  web\n    page\n"},
		{"intermediate first", []string{"api", "main"}, "  web\n    page\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newStackFixture(t)
			f.start("core")
			f.ok("add", "api")
			f.ok("add", "web")
			f.ok("add", "page")
			f.ok("add", "cli", "--parent", "api")
			f.ok("add", "sibling", "--parent", "main")
			f.ok("trunk", "add", "api", "web")
			f.git("switch", "main")
			branches := f.git("show-ref", "--heads")
			f.ok(append([]string{"trunk", "remove"}, test.remove...)...)
			if got := f.ok("list"); got != test.stacks {
				t.Fatal(got)
			}
			f.assert(branches, "show-ref", "--heads")
			f.assert("main", "branch", "--show-current")
			f.ok("rebase", "page")
			f.ok(append([]string{"trunk", "remove"}, test.remove...)...)
			f.ok("trunk", "remove", "missing")
			if got := f.ok("list"); got != test.stacks {
				t.Fatal(got)
			}
		})
	}
}

func TestStackRequiresTrunkForRecordedRelationships(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	f.ok("add", "api")
	// Older versions kept the parent links when removing a trunk.
	s, close, err := openStack(f.dir, true)
	if err != nil {
		t.Fatal(err)
	}
	delete(s.Trunks, "main")
	err = s.save()
	close()
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ok("list"); got != "" {
		t.Fatal(got)
	}
	for _, parent := range []string{"main", "core", "api"} {
		f.fails("configured trunk", "view", parent)
		f.fails("configured trunk", "rebase", parent)
		f.fails("tod stack trunk add "+parent, "add", "new", "--parent", parent)
	}
	f.fails("tod stack trunk add core", "add", "api")
	f.assert("", "branch", "--list", "new")
	f.ok("trunk", "add", "main")
	if got := f.ok("list"); got != "  main\n    core\n*     api\n" {
		t.Fatal(got)
	}
}

func TestStackDetachTrunkLayer(t *testing.T) {
	for _, command := range []string{"remove", "unstack"} {
		t.Run(command, func(t *testing.T) {
			f := newStackFixture(t)
			f.start("api")
			api := f.commit("api", "api work")
			f.ok("add", "web")
			web := f.commit("web", "web work")
			f.ok("trunk", "add", "api")
			f.git("switch", "main")
			f.git("merge", "--no-ff", "-m", "land api", "api")
			f.ok("rebase")
			if got := f.ok("view"); !strings.Contains(got, "api [merged]") {
				t.Fatal(got)
			}
			f.ok("rebase", "web")
			f.assert(web, "rev-parse", "web")
			f.ok(command, "api")
			if got := f.ok("list"); got != "  api\n    web\n" {
				t.Fatal(got)
			}
			if got := f.ok("trunk", "list"); got != "api\nmain\n" {
				t.Fatal(got)
			}
			f.ok("rebase", "api")
			f.assert(api, "rev-parse", "web^")
		})
	}
}

func TestStackRegistrationPreservesWorktrees(t *testing.T) {
	f := newStackFixture(t)
	f.ok("trunk", "add", "main")
	f.git("branch", "child")
	other := f.linked("child")
	writeTestFile(t, filepath.Join(other.dir, "base"), "other edit")
	writeTestFile(t, filepath.Join(f.dir, "base"), "staged")
	f.git("add", "base")
	writeTestFile(t, filepath.Join(f.dir, "base"), "unstaged")
	before := f.git("status", "--porcelain")
	out := f.ok("add", "child")
	if !strings.Contains(out, filepath.Base(other.dir)) {
		t.Fatal(out)
	}
	f.assert(before, "status", "--porcelain")
	f.assert("main", "branch", "--show-current")
	other.assert("M base", "status", "--porcelain")
	f.ok("add", "local")
	f.assert(before, "status", "--porcelain")
	f.assert("local", "branch", "--show-current")
}

func TestStackRegistrationChecksCheckoutBeforeCreatingRefs(t *testing.T) {
	f := newStackFixture(t)
	f.git("checkout", "-b", "target")
	f.commit("base", "target")
	writeTestFile(t, filepath.Join(f.dir, "collision.ignored"), "tracked")
	f.git("add", "-f", "collision.ignored")
	f.git("commit", "-m", "track ignored file")
	f.git("checkout", "main")
	f.ok("trunk", "add", "target")
	writeTestFile(t, filepath.Join(f.dir, "collision.ignored"), "mine")
	f.fails("collision.ignored", "add", "new", "--parent", "target")
	f.assert("", "branch", "--list", "new")
	got, _ := os.ReadFile(filepath.Join(f.dir, "collision.ignored"))
	if string(got) != "mine" {
		t.Fatal(string(got))
	}
	if err := os.Remove(filepath.Join(f.dir, "collision.ignored")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(f.dir, "base"), "local edits")
	f.fails("base", "add", "new", "--parent", "target")
	f.assert("", "branch", "--list", "new")
	if got := f.ok("list"); got != "" {
		t.Fatal(got)
	}
}

func TestStackScopesAndStatus(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	f.commit("core", "one")
	f.ok("add", "api")
	f.commit("api", "one")
	f.ok("add", "cli", "--parent", "core")
	oldCLI := f.commit("cli", "one")
	f.git("checkout", "core")
	core := f.commit("core", "two")
	f.git("checkout", "main")
	main := f.commit("base", "two")
	f.ok("restack", "api", "--upstack")
	f.assert(core, "rev-parse", "api^")
	f.assert(oldCLI, "rev-parse", "cli")
	if got := f.ok("view"); strings.Count(got, "[needs rebase]") != 3 {
		t.Fatal(got)
	}
	f.ok("rebase", "core", "--upstack", "--downstack")
	f.assert(main, "rev-parse", "core~2")
	f.assert(oldCLI, "rev-parse", "cli")
	f.ok("rebase", "api", "--downstack")
	f.assert(f.git("rev-parse", "core"), "rev-parse", "api^")
	f.assert(oldCLI, "rev-parse", "cli")
	f.ok("rebase")
	newCLI := f.git("rev-parse", "cli")
	f.assert(f.git("rev-parse", "core"), "rev-parse", "cli^")
	f.ok("rebase")
	f.assert(newCLI, "rev-parse", "cli")
	f.assert("main", "branch", "--show-current")
	if got := f.ok("view"); strings.Contains(got, "[") {
		t.Fatal(got)
	}
}

func TestStackDetectsLandedLayer(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	core := f.commit("core", "one")
	f.ok("add", "api")
	f.commit("api", "one")
	f.ok("add", "empty", "--parent", "core")
	f.git("checkout", "main")
	f.git("merge", "--no-ff", "-m", "land core", "core")
	main := f.git("rev-parse", "main")
	f.ok("rebase")
	f.assert(core, "rev-parse", "core")
	f.assert(main, "rev-parse", "api^")
	f.assert(main, "rev-parse", "empty")
	f.git("branch", "-d", "core")
	if got := f.ok("show", "main"); !strings.Contains(got, "core [merged]") || strings.Contains(got, "empty [merged]") {
		t.Fatal(got)
	}
	f.ok("remove", "core")
	if got := f.ok("view", "api"); got != "* main\n    api\n" {
		t.Fatal(got)
	}
	if got := f.ok("view", "empty"); got != "* main\n    empty\n" {
		t.Fatal(got)
	}
	f.ok("rebase", "api")
}

func TestStackDeletedSquashMergeAndRepair(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	f.commit("core", "one")
	f.ok("add", "api")
	f.commit("api", "one")
	f.ok("add", "cli", "--parent", "core")
	f.commit("cli", "one")
	f.git("checkout", "main")
	f.git("merge", "--squash", "core")
	f.git("commit", "-m", "squash")
	main := f.git("rev-parse", "HEAD")
	f.git("branch", "-D", "core")
	f.fails("missing", "rebase")
	f.ok("remove", "core")
	f.ok("rebase", "api")
	f.ok("rebase", "cli")
	f.assert(main, "rev-parse", "api^")
	f.assert(main, "rev-parse", "cli^")
	f.git("checkout", "api")
	f.git("reset", "--hard", "main~")
	f.commit("api", "new history")
	f.fails("api", "rebase")
	f.git("rebase", "main")
	f.ok("add", "api")
	f.ok("rebase")
	if got := f.ok("view"); got != "  main\n*   api\n" {
		t.Fatal(got)
	}
}

func stackConflict(t *testing.T) (stackFixture, stackFixture, string, string) {
	t.Helper()
	f := newStackFixture(t)
	f.start("a")
	oldA := f.commit("clean", "a")
	f.ok("add", "b")
	oldB := f.commit("base", "conflict child\n")
	f.git("checkout", "main")
	b := f.linked("b")
	f.commit("base", "conflict main\n")
	return f, b, oldA, oldB
}

func TestStackRebaseRecovery(t *testing.T) {
	for _, mode := range []string{"continue", "abort", "changed ref", "changed worktree"} {
		t.Run(mode, func(t *testing.T) {
			f, b, oldA, oldB := stackConflict(t)
			err := f.fails("tod stack rebase --continue", "rebase")
			for _, part := range []string{b.dir, "base", "tod stack rebase --abort"} {
				if !strings.Contains(err, part) {
					t.Fatal(err)
				}
			}
			if moved := f.git("rev-parse", "a"); moved == oldA {
				t.Fatal("previous step did not run")
			}
			f.ok("list")
			b.ok("trunk", "list")
			b.ok("view", "b")
			f.fails("in progress", "unstack", "a")
			f.fails("in progress", "trunk", "add", "a")
			b.fails("in progress", "trunk", "remove", "main")
			if mode == "continue" {
				writeTestFile(t, filepath.Join(b.dir, "base"), "resolved\n")
				b.git("add", "base")
				f.ok("rebase", "--continue")
				b.assert("resolved", "show", "HEAD:base")
				b.assert(f.git("rev-parse", "a"), "rev-parse", "HEAD^")
			} else {
				if mode == "changed ref" {
					after := f.git("rev-parse", "a")
					f.git("update-ref", "refs/heads/a", oldA, after)
					b.fails("a", "rebase", "--abort")
					f.git("update-ref", "refs/heads/a", after, oldA)
				}
				if mode == "changed worktree" {
					third := f.linked("a")
					b.fails("a", "rebase", "--abort")
					third.git("checkout", "--detach")
				}
				b.ok("rebase", "--abort")
				f.assert(oldA, "rev-parse", "a")
				b.assert(oldB, "rev-parse", "HEAD")
				b.assert("conflict child", "show", "HEAD:base")
			}
			f.assert("main", "branch", "--show-current")
			b.assert("b", "branch", "--show-current")
			f.assert("", "status", "--porcelain")
			b.assert("", "status", "--porcelain")
			f.fails("no stack rebase", "rebase", "--abort")
		})
	}
}

func TestStackRegistrationInfersOldParentFromReflog(t *testing.T) {
	f := newStackFixture(t)
	f.git("switch", "-c", "parent")
	old := f.commit("parent", "old")
	f.git("switch", "-c", "child")
	f.commit("child", "work")
	f.git("switch", "parent")
	f.git("reset", "--hard", "main")
	newTip := f.commit("parent", "rewritten")
	f.start("parent")
	f.ok("add", "child")
	s, close, err := openStack(f.dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer close()
	if s.Layers["child"].Fork != old {
		t.Fatalf("fork = %s, want %s", s.Layers["child"].Fork, old)
	}
	f.ok("add", "child")
	f.ok("rebase", "--upstack")
	f.assert(newTip, "rev-parse", "child^")
	f.assert("rewritten", "show", "child:parent")
}

func TestStackNativeReplayLinearizesSideCommits(t *testing.T) {
	f := newStackFixture(t)
	f.start("child")
	f.commit("child", "one")
	f.git("switch", "-c", "side")
	side := f.commit("side", "side")
	f.git("switch", "child")
	f.commit("child", "two")
	f.git("merge", "--no-ff", "-m", "merge side", "side")
	f.git("switch", "main")
	f.commit("base", "changed")
	f.git("config", "rebase.updateRefs", "true")
	f.git("config", "rebase.rebaseMerges", "true")
	f.ok("rebase")
	f.assert("", "rev-list", "--merges", "main..child")
	f.assert("3", "rev-list", "--count", "main..child")
	f.assert("side", "show", "child:side")
	f.assert(side, "rev-parse", "side")
}

func TestStackRepairAmbiguousLandedBoundary(t *testing.T) {
	f := newStackFixture(t)
	f.start("a")
	a := f.commit("a", "work")
	f.ok("add", "core", "--parent", "main")
	old := f.commit("core", "original")
	f.ok("add", "api")
	f.commit("api", "work")
	f.ok("add", "client")
	f.commit("client", "work")
	f.git("switch", "core")
	f.git("reset", "--hard", "main")
	f.commit("core", "replacement")
	f.git("switch", "main")
	f.git("merge", "--squash", "core")
	f.git("commit", "-m", "land replacement")
	view := f.ok("view", "core")
	err := f.fails(`uncertain replay boundary for "api" onto "main"`, "remove", "core")
	if !strings.Contains(err, "retry tod stack remove core") {
		t.Fatal(err)
	}
	if got := f.ok("view", "core"); got != view {
		t.Fatal(got)
	}
	f.assert(a, "rev-parse", "a")
	f.git("rebase", "--onto", "main", old, "api")
	f.ok("remove", "core")
	f.ok("rebase")
	f.assert(f.git("rev-parse", "main"), "rev-parse", "api^")
	f.assert(f.git("rev-parse", "api"), "rev-parse", "client^")
	if view := f.ok("view"); view != "  main\n*   api\n      client\n" {
		t.Fatal(view)
	}
}

func TestStackLandedIntermediateFork(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	f.ok("add", "api")
	f.git("switch", "core")
	f.commit("core", "intermediate")
	f.git("switch", "api")
	f.git("merge", "--ff-only", "core")
	f.commit("api", "own work")
	f.git("switch", "core")
	landed := f.commit("core", "final")
	f.git("switch", "main")
	f.git("merge", "--squash", "core")
	f.git("commit", "-m", "land core")
	other := f.linked("core")
	api := f.git("rev-parse", "api")
	f.ok("remove", "core")
	f.assert(api, "rev-parse", "api")
	if got := f.ok("view"); got != "* main\n    api [needs rebase]\n" {
		t.Fatal(got)
	}
	f.ok("rebase")
	other.assert(landed, "rev-parse", "HEAD")
	f.assert("1", "rev-list", "--count", "main..api")
	f.assert("final", "show", "api:core")
}

func TestStackRemoveWithMergedDescendant(t *testing.T) {
	f := newStackFixture(t)
	f.start("core")
	f.commit("core", "core work")
	f.ok("add", "api")
	f.commit("api", "api work")
	f.ok("add", "gui")
	f.commit("gui", "gui work")
	f.git("switch", "core")
	f.git("merge", "--ff-only", "api")
	f.ok("rebase", "api", "--downstack")
	f.git("switch", "main")
	f.git("merge", "--squash", "core")
	f.git("commit", "-m", "land core")
	main := f.git("rev-parse", "main")
	f.ok("remove", "core")
	f.ok("remove", "api")
	f.ok("rebase", "main")
	f.assert(main, "rev-parse", "gui^")
	f.assert("gui work", "show", "gui:gui")
	if got := f.ok("view"); got != "* main\n    gui\n" {
		t.Fatal(got)
	}
}

func TestStackMissingAndDirtyWorktreePreflight(t *testing.T) {
	f := newStackFixture(t)
	f.start("a")
	old := f.commit("a", "work")
	f.ok("add", "b")
	f.commit("b", "work")
	f.ok("add", "c")
	f.git("switch", "main")
	f.commit("base", "new")
	b := f.linked("b")
	writeTestFile(t, filepath.Join(b.dir, "untracked"), "mine")
	f.fails("untracked", "rebase")
	f.assert(old, "rev-parse", "a")
	// A dirty worktree and an absent descendant outside the selected
	// range do not prevent a scoped update.
	f.git("branch", "-D", "c")
	f.ok("rebase", "a", "--downstack")
	f.assert(f.git("rev-parse", "main"), "rev-parse", "a^")
	b.assert("?? untracked", "status", "--porcelain")
	f.git("switch", "--detach")
	b.git("branch", "-D", "a")
	view := f.ok("view", "b")
	for _, want := range []string{"a [missing]", "b [parent missing]", "c [missing]"} {
		if !strings.Contains(view, want) {
			t.Fatal(view)
		}
	}
	b.fails("restore missing", "add", "b")
}

func TestStackBlockedIntermediateReplayFile(t *testing.T) {
	f := newStackFixture(t)
	f.start("child")
	writeTestFile(t, filepath.Join(f.dir, "saved.ignored"), "tracked temporarily")
	f.git("add", "-f", "saved.ignored")
	f.git("commit", "-m", "add transient path")
	f.git("rm", "saved.ignored")
	f.git("commit", "-m", "remove transient path")
	child := f.commit("child", "work")
	f.git("switch", "main")
	f.commit("base", "updated")
	writeTestFile(t, filepath.Join(f.dir, "saved.ignored"), "personal data")
	f.fails("saved.ignored", "rebase")
	f.assert(child, "rev-parse", "child")
	f.assert("main", "branch", "--show-current")
	data, err := os.ReadFile(filepath.Join(f.dir, "saved.ignored"))
	if err != nil || string(data) != "personal data" {
		t.Fatalf("ignored path: %s, %v", data, err)
	}
}

func TestStackInterruptedProgress(t *testing.T) {
	for _, mode := range []string{"continue", "abort", "changed"} {
		t.Run(mode, func(t *testing.T) {
			f, b, oldA, oldB := stackConflict(t)
			f.fails("conflict", "rebase")
			s, close, err := openStack(f.dir, false)
			if err != nil {
				t.Fatal(err)
			}
			defer close()
			step := s.Run.current()
			writeTestFile(t, filepath.Join(b.dir, "base"), "resolved")
			b.git("add", "base")
			// Git completed its update, but tod did not yet save the result.
			if err := runStackGitAction(step.Dir, s.Run.marker(), "-c", "core.editor=true", "rebase", "--continue"); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "abort":
				b.ok("rebase", "--abort")
				f.assert(oldA, "rev-parse", "a")
				b.assert(oldB, "rev-parse", "HEAD")
			case "continue":
				b.ok("rebase", "--continue")
				b.assert(f.git("rev-parse", "a"), "rev-parse", "HEAD^")
			case "changed":
				newTip := b.commit("unrelated", "later user commit")
				f.fails("cannot identify the change to \"b\"", "rebase", "--abort")
				b.assert(newTip, "rev-parse", "HEAD")
				f.fails("in progress", "unstack")
			}
		})
	}
}

func TestStackLockAcrossWorktrees(t *testing.T) {
	f := newStackFixture(t)
	f.start("child")
	b := f.linked("main")
	_, unlock, err := openStack(f.dir, true)
	if err != nil {
		t.Fatal(err)
	}
	b.fails("could not lock", "add", "other")
	if out := b.ok("list"); out != "* main\n    child\n" {
		t.Fatal(out)
	}
	unlock()
	b.ok("add", "other")
}

func TestStackActiveGitOperation(t *testing.T) {
	f := newStackFixture(t)
	f.start("a")
	old := f.commit("base", "child")
	f.git("switch", "main")
	f.commit("base", "main")
	b := f.linked("a")
	// An independent Git rebase detaches HEAD but still reserves a.
	if _, err := stackGit(b.dir, "rebase", "main"); err == nil {
		t.Fatal("expected a conflict")
	}
	b.fails("finish or abort", "add", "new", "--parent", "main")
	f.fails("rebase-merge", "rebase")
	f.assert(old, "rev-parse", "a")
	b.git("rebase", "--abort")
}

func TestStackRecoveryFromInitiatingWorktreeConflict(t *testing.T) {
	f := newStackFixture(t)
	f.start("child")
	old := f.commit("base", "child")
	f.git("switch", "main")
	f.commit("base", "main")
	f.git("branch", "observer")
	observer := f.linked("observer")
	f.fails("conflict", "rebase")
	f.assert("", "branch", "--show-current")
	observer.ok("rebase", "--abort")
	f.assert(old, "rev-parse", "child")
	f.assert("main", "branch", "--show-current")
	observer.assert("observer", "branch", "--show-current")
}

func TestStackAbortRestoresCompletedLinkedCheckout(t *testing.T) {
	f, b, oldA, oldB := stackConflict(t)
	a := f.linked("a")
	f.fails("conflict", "rebase")
	a.assert("conflict main", "show", "HEAD:base")
	writeTestFile(t, filepath.Join(a.dir, "local"), "keep this")
	b.fails("local", "rebase", "--abort")
	if err := os.Remove(filepath.Join(a.dir, "local")); err != nil {
		t.Fatal(err)
	}
	f.ok("rebase", "--abort")
	a.assert(oldA, "rev-parse", "HEAD")
	a.assert("", "status", "--porcelain")
	a.assert("a", "branch", "--show-current")
	data, err := os.ReadFile(filepath.Join(a.dir, "base"))
	if err != nil || string(data) != "base\n" {
		t.Fatalf("restored file: %q, %v", data, err)
	}
	b.assert(oldB, "rev-parse", "HEAD")
}

func TestStackRegistrationRejectsSideParent(t *testing.T) {
	f := newStackFixture(t)
	f.git("switch", "-c", "parent")
	f.commit("parent", "work")
	f.git("switch", "-c", "child", "main")
	f.commit("child", "work")
	f.git("merge", "--no-ff", "-m", "merge parent", "parent")
	f.ok("trunk", "add", "parent")
	err := f.fails("uncertain replay boundary", "add", "child", "--parent", "parent")
	for _, part := range []string{"parent", "child", "keeping only", "--parent parent"} {
		if !strings.Contains(err, part) {
			t.Fatal(err)
		}
	}
	if list := f.ok("list"); list != "" {
		t.Fatal(list)
	}
}

func TestStackRegistrationPreservesMatchingStagedChange(t *testing.T) {
	f := newStackFixture(t)
	f.git("switch", "-c", "trunk2")
	f.commit("base", "updated")
	f.git("switch", "main")
	writeTestFile(t, filepath.Join(f.dir, "base"), "updated")
	f.git("add", "base")
	before := f.git("diff", "--cached")
	f.ok("trunk", "add", "trunk2")
	f.fails("staged path", "add", "new", "--parent", "trunk2")
	f.assert(before, "diff", "--cached")
	f.assert("", "branch", "--list", "new")
}

func TestStackAbortPreservesSubsequentTrackedEdit(t *testing.T) {
	f, b, _, _ := stackConflict(t)
	f.fails("conflict", "rebase")
	writeTestFile(t, filepath.Join(b.dir, "clean"), "later edit")
	b.fails("subsequent edits to \"clean\"", "rebase", "--abort")
	got, err := os.ReadFile(filepath.Join(b.dir, "clean"))
	if err != nil || string(got) != "later edit" {
		t.Fatal(string(got), err)
	}
	b.git("restore", "clean")
	f.ok("rebase", "--abort")
}

func TestStackEmptyChildOnRewrittenParent(t *testing.T) {
	f := newStackFixture(t)
	f.start("parent")
	f.commit("parent", "before rewrite")
	f.ok("add", "empty")
	f.git("switch", "parent")
	f.git("reset", "--hard", "main")
	newTip := f.commit("parent", "after rewrite")
	f.ok("rebase", "empty", "--upstack")
	f.assert(newTip, "rev-parse", "empty")
	if got := f.ok("show"); strings.Contains(got, "[merged]") {
		t.Fatal(got)
	}
}

// gh stack accepts a native Git continuation or skip which completes its
// interrupted rebase. The finish reflog must still be the last branch update.
func TestStackRecoveryAfterNativeGitCompletion(t *testing.T) {
	for _, action := range []string{"skip", "continue", "abort", "subsequent commit"} {
		t.Run(action, func(t *testing.T) {
			f, b, oldA, oldB := stackConflict(t)
			f.fails("conflict", "rebase")
			if action == "skip" {
				b.git("rebase", "--skip")
			} else {
				writeTestFile(t, filepath.Join(b.dir, "base"), "resolved\n")
				b.git("add", "base")
				b.git("-c", "core.editor=true", "rebase", "--continue")
			}
			switch action {
			case "abort":
				f.ok("rebase", "--abort")
				f.assert(oldA, "rev-parse", "a")
				b.assert(oldB, "rev-parse", "HEAD")
			case "subsequent commit":
				tip := b.commit("later", "user work")
				f.fails("cannot identify", "rebase", "--continue")
				f.fails("cannot identify", "rebase", "--abort")
				b.assert(tip, "rev-parse", "HEAD")
			default:
				f.ok("rebase", "--continue")
				if action == "skip" {
					b.assert(f.git("rev-parse", "a"), "rev-parse", "HEAD")
				} else {
					b.assert(f.git("rev-parse", "a"), "rev-parse", "HEAD^")
				}
				f.assert("main", "branch", "--show-current")
				b.assert("b", "branch", "--show-current")
			}
		})
	}
}

// gh stack excludes the later parent fork recovered from its reflog.
func TestStackRebaseAfterParentAdvancesAndAmends(t *testing.T) {
	f := newStackFixture(t)
	f.start("parent")
	f.commit("parent", "first\n")
	f.ok("add", "child")
	f.commit("child", "own work\n")
	f.git("switch", "parent")
	f.commit("parent", "second\n")
	f.git("switch", "child")
	f.git("rebase", "parent")
	f.git("switch", "parent")
	writeTestFile(t, filepath.Join(f.dir, "parent"), "amended second\n")
	f.git("add", "parent")
	f.git("commit", "--amend", "--no-edit")
	parent := f.git("rev-parse", "HEAD")
	f.ok("rebase")
	f.assert(parent, "rev-parse", "child^")
	f.assert("1", "rev-list", "--count", "parent..child")
	f.assert("amended second", "show", "child:parent")
	f.assert("own work", "show", "child:child")
	f.ok("rebase")
	f.assert(parent, "rev-parse", "child^")
}

func TestStackRecoveryAfterWorktreeMove(t *testing.T) {
	for _, action := range []string{"continue", "abort"} {
		for _, origin := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/origin=%t", action, origin), func(t *testing.T) {
				f, b, oldA, oldB := stackConflict(t)
				initiator := f
				if origin {
					initiator = b
				}
				initiator.fails("conflict", "rebase")
				moved := filepath.Join(t.TempDir(), "moved conflict worktree")
				f.git("worktree", "move", b.dir, moved)
				b.dir = moved
				if action == "continue" {
					writeTestFile(t, filepath.Join(b.dir, "base"), "resolved\n")
					b.git("add", "base")
				}
				f.ok("rebase", "--"+action)
				b.assert("b", "branch", "--show-current")
				if action == "abort" {
					f.assert(oldA, "rev-parse", "a")
					b.assert(oldB, "rev-parse", "HEAD")
				} else {
					b.assert(f.git("rev-parse", "a"), "rev-parse", "HEAD^")
				}
				f.fails("no stack rebase", "rebase", "--abort")
			})
		}
	}
}

// gh stack retains work between the landed head and the recorded child fork
// when that extra parent history is absent from the active destination.
func TestStackMergedParentPreservesUnlandedInheritedWork(t *testing.T) {
	for _, squash := range []bool{false, true} {
		t.Run(fmt.Sprintf("squash=%t", squash), func(t *testing.T) {
			f := newStackFixture(t)
			f.start("core")
			landed := f.commit("core", "landed work")
			f.commit("extra", "unlanded parent work")
			f.ok("add", "child")
			f.commit("child", "own work")
			f.git("switch", "core")
			f.git("reset", "--hard", landed)
			f.git("switch", "main")
			if squash {
				f.git("merge", "--squash", "core")
				f.git("commit", "-m", "squash landed work")
			} else {
				f.git("merge", "--ff-only", "core")
			}
			f.ok("remove", "core")
			f.ok("rebase")
			f.assert("unlanded parent work", "show", "child:extra")
			f.assert("own work", "show", "child:child")
			f.assert("2", "rev-list", "--count", "main..child")
			head := f.git("rev-parse", "child")
			f.git("branch", "-D", "core")
			f.ok("rebase")
			f.assert(head, "rev-parse", "child")
		})
	}
}
