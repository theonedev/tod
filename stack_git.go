package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

var stackGitLog = log.New(io.Discard, "", 0)

func stackGitCommand(dir string, args ...string) *exec.Cmd {
	// Keep each operation local to the selected branch and worktree, even
	// when the user normally enables recursive checkouts or automatic stashes.
	options := []string{"-c", "submodule.recurse=false", "-c", "rebase.updateRefs=false",
		"-c", "rebase.autoStash=false", "-c", "rebase.rebaseMerges=false",
		"-c", "rebase.autoSquash=false"}
	cmd := exec.Command("git", append(options, args...)...)
	cmd.Dir = dir
	cmd.Env = environmentWith("GIT_NO_LAZY_FETCH", "1")
	return cmd
}

func stackRawGit(dir string, args ...string) ([]byte, error) {
	return runGit(stackGitCommand(dir, args...), "git "+strings.Join(args, " "), stackGitLog)
}

func stackGit(dir string, args ...string) (string, error) {
	out, err := stackRawGit(dir, args...)
	return strings.TrimSuffix(string(out), "\n"), err
}

// Several Git queries use one particular exit code for a negative answer.
func optionalGit(dir string, args ...string) (string, error) {
	out, err := stackGit(dir, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return out, err
}

func branchTip(dir, name string) (string, error) {
	return optionalGit(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+name+"^{commit}")
}

func stackHead(dir string) (string, error) {
	ref, err := optionalGit(dir, "symbolic-ref", "--quiet", "HEAD")
	return strings.TrimPrefix(ref, "refs/heads/"), err
}

func ancestor(dir, older, newer string) (bool, error) {
	_, err := stackGit(dir, "merge-base", "--is-ancestor", older, newer)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func firstParent(dir, older, newer string) (bool, error) {
	if older == newer {
		return true, nil
	}
	// Exclude the candidate's ancestors to avoid walking to the root of
	// the repository for each query.
	path, err := stackGit(dir, "rev-list", "--first-parent", newer, "--not", older+"^@")
	for _, id := range strings.Fields(path) {
		if id == older {
			return true, nil
		}
	}
	return false, err
}

type stackWorktrees map[string][]string

func (owners stackWorktrees) unique(branch string) (string, error) {
	switch paths := owners[branch]; len(paths) {
	case 0:
		return "", nil
	case 1:
		return paths[0], nil
	default:
		return "", fmt.Errorf("branch %q has multiple owning worktrees: %s", branch, strings.Join(paths, ", "))
	}
}

func worktreeOwners(dir string) (stackWorktrees, error) {
	raw, err := stackRawGit(dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	owners := stackWorktrees{}
	for _, record := range strings.Split(string(raw), "\x00\x00") {
		fields := strings.Split(record, "\x00")
		path, ok := strings.CutPrefix(fields[0], "worktree ")
		if !ok {
			continue
		}
		for _, field := range fields[1:] {
			if name, ok := strings.CutPrefix(field, "branch refs/heads/"); ok {
				owners[name] = append(owners[name], path)
			}
			if field == "detached" {
				// Git reserves the original branch throughout a native
				// rebase, although worktree list reports a detached HEAD.
				gitDir, err := stackGit(path, "rev-parse", "--absolute-git-dir")
				if err != nil {
					continue
				} // An unrelated, unavailable checkout.
				for _, backend := range []string{"rebase-merge", "rebase-apply"} {
					data, err := os.ReadFile(filepath.Join(gitDir, backend, "head-name"))
					if err == nil {
						if name, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "refs/heads/"); ok {
							owners[name] = append(owners[name], path)
						}
					}
				}
			}
		}
	}
	return owners, nil
}

func gitOperation(dir string) (string, error) {
	gitDir, err := stackGit(dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	for _, op := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer", "BISECT_START"} {
		_, err := os.Stat(filepath.Join(gitDir, op))
		if err == nil {
			return op, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
	return "", nil
}

func requireIdle(dir string) error {
	op, err := gitOperation(dir)
	if err == nil && op != "" {
		return fmt.Errorf("finish or abort Git operation %s in %s first", op, dir)
	}
	return err
}

func requireClean(dir string, untracked bool) error {
	mode := "--untracked-files=no"
	if untracked {
		mode = "--untracked-files=all"
	}
	status, err := stackGit(dir, "status", "--porcelain", mode, "--ignore-submodules=none")
	if err == nil && status != "" {
		return fmt.Errorf("worktree %s must be clean:\n%s", dir, status)
	}
	return err
}

// Git's rebase and reset can overwrite ignored files. Compare local paths
// with the target trees and every path that can appear during the replay.
// Check both directions for file/directory collisions.
func protectStackFiles(dir string, trees []string, replayRange string) error {
	raw, err := stackGit(dir, "ls-files", "--others", "-z")
	if err != nil || raw == "" {
		return err
	}
	ignoreCase, err := optionalGit(dir, "config", "--bool", "--get", "core.ignorecase")
	if err != nil {
		return err
	}
	normalize := func(path string) string {
		path = strings.TrimSuffix(path, "/")
		if ignoreCase == "true" {
			return strings.ToLower(path)
		}
		return path
	}
	locals := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	for i, path := range locals {
		locals[i] = normalize(path)
	}
	sort.Strings(locals)
	check := func(names string) error {
		for _, name := range strings.Split(names, "\x00") {
			if name == "" {
				continue
			}
			name = normalize(name)
			for path := name; path != "."; path = filepath.ToSlash(filepath.Dir(path)) {
				if i := sort.SearchStrings(locals, path); i < len(locals) && locals[i] == path {
					return fmt.Errorf("checkout or replay would overwrite %q in %s", path, dir)
				}
			}
			i := sort.SearchStrings(locals, name+"/")
			if i < len(locals) && strings.HasPrefix(locals[i], name+"/") {
				return fmt.Errorf("checkout or replay would overwrite %q in %s", locals[i], dir)
			}
		}
		return nil
	}
	for _, tree := range trees {
		names, err := stackGit(dir, "ls-tree", "-rz", "--name-only", tree)
		if err != nil {
			return err
		}
		if err := check(names); err != nil {
			return err
		}
	}
	if replayRange != "" {
		names, err := stackGit(dir, "log", "--format=", "--no-merges", "--name-only", "--no-renames", "-z", replayRange)
		if err != nil {
			return err
		}
		return check(names)
	}
	return nil
}

func checkRegistrationCheckout(dir, tip string) error {
	if err := protectStackFiles(dir, []string{tip}, ""); err != nil {
		return err
	}
	head, err := optionalGit(dir, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return err
	}
	if head == "" {
		// An orphan checkout can have an index, even without a HEAD.
		head, err = stackGit(dir, "mktree")
		if err != nil {
			return err
		}
	}
	if _, err := stackGit(dir, "read-tree", "-n", "-m", "-u", head, tip); err != nil {
		return err
	}
	staged, err := stackGit(dir, "diff", "--cached", "--no-renames", "--name-only", "-z", head, "--")
	if err != nil || staged == "" {
		return err
	}
	// Git allows a switch when the staged blob equals the target blob.
	// That silently drops the staged change relative to the new HEAD.
	changed, err := stackGit(dir, "diff", "--no-renames", "--name-only", "-z", head, tip, "--")
	if err != nil {
		return err
	}
	paths := map[string]bool{}
	for _, path := range strings.Split(changed, "\x00") {
		paths[path] = true
	}
	for _, path := range strings.Split(staged, "\x00") {
		if path != "" && paths[path] {
			return fmt.Errorf("checkout would change staged path %q in %s", path, dir)
		}
	}
	return nil
}

func stackCheckout(dir, branch string) error {
	tip, err := branchTip(dir, branch)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("cannot check out missing branch %q in %s", branch, dir)
	}
	if err := protectStackFiles(dir, []string{tip}, ""); err != nil {
		return err
	}
	_, err = stackGit(dir, "switch", "--no-overwrite-ignore", "--no-guess", "--", branch)
	return err
}

func updateStackRefs(dir, input string) error {
	cmd := stackGitCommand(dir, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(input)
	_, err := runGit(cmd, "git update-ref --stdin", stackGitLog)
	return err
}

func runStackGitAction(dir, marker string, args ...string) error {
	cmd := stackGitCommand(dir, args...)
	cmd.Env = append(cmd.Environ(), "GIT_REFLOG_ACTION="+marker)
	_, err := runGit(cmd, "git "+strings.Join(args, " "), stackGitLog)
	return err
}

// Read the same snapshot of branch tips for planning and recovery checks.
func localStackTips(dir string) (map[string]string, error) {
	refs, err := stackGit(dir, "for-each-ref", "--format=%(refname:lstrip=2) %(objectname)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	tips := map[string]string{}
	for _, line := range strings.Split(refs, "\n") {
		if name, tip, ok := strings.Cut(line, " "); ok {
			tips[name] = tip
		}
	}
	return tips, nil
}
