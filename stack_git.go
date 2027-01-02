package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var quietGit = log.New(io.Discard, "", 0)

type stackRepo struct {
	dir, remote, project string
}

func localRepo(dir string) (*stackRepo, error) {
	root, err := gitOutput(dir, quietGit, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	return &stackRepo{dir: root}, nil
}

// A qualified PR can belong to a different remote than the checkout's default.
func matchingRepo(dir, project string) (*stackRepo, error) {
	remote, _, err := findProjectRemote(dir, true, project)
	if errors.Is(err, errNoCurrentProject) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := localRepo(dir)
	if err != nil {
		return nil, err
	}
	r.remote, r.project = remote, project
	return r, nil
}

func (r *stackRepo) git(args ...string) (string, error) {
	data, err := r.raw(nil, args...)
	return strings.TrimSpace(string(data)), err
}

func (r *stackRepo) raw(input io.Reader, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	// Do not contact a promisor remote during local checks or offline
	// recovery. Fetch missing history explicitly when allowed.
	cmd.Env = environmentWith("GIT_NO_LAZY_FETCH", "1")
	cmd.Stdin = input
	return runGit(cmd, "git "+strings.Join(args, " "), quietGit)
}

func (r *stackRepo) networkGit(args ...string) ([]byte, error) {
	// Scope the HTTP credential to the configured server. SSH remotes use Git's normal credentials.
	cmd, cleanup, err := newTrustedGitCommand(r.dir, append([]string{"-c", "http." + config.ServerUrl + "/.extraHeader=Authorization: Bearer " + config.AccessToken}, args...)...)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	cmd.Env = environmentWith("GIT_TERMINAL_PROMPT", "0")
	return runGit(cmd, "git "+strings.Join(args, " "), quietGit)
}

func gitExited(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func (r *stackRepo) branch() (string, error) {
	ref, err := r.git("symbolic-ref", "--quiet", "HEAD")
	if gitExited(err, 1) {
		return "", nil
	}
	return strings.TrimPrefix(ref, "refs/heads/"), err
}

func (r *stackRepo) tip(name string) (string, error) {
	hash, err := r.git("rev-parse", "--verify", "--quiet", "refs/heads/"+name)
	if gitExited(err, 1) {
		return "", nil
	}
	return hash, err
}

func (r *stackRepo) ancestor(base, tip string) (bool, error) {
	_, err := r.git("merge-base", "--is-ancestor", base, tip)
	if gitExited(err, 1) {
		return false, nil
	}
	return err == nil, err
}

type localBranch struct {
	tip, remote, merge string
}

func (b localBranch) tracks(remote, branch string) bool {
	return b.remote == remote && b.merge == "refs/heads/"+branch
}

func (r *stackRepo) inspect(name string) (localBranch, error) {
	tip, err := r.tip(name)
	state := localBranch{tip: tip}
	if err != nil || tip == "" {
		return state, err
	}
	for key, dest := range map[string]*string{"remote": &state.remote, "merge": &state.merge} {
		v, err := r.git("config", "--get-all", "branch."+name+"."+key)
		if err != nil && !gitExited(err, 1) {
			return state, err
		}
		*dest = v
	}
	return state, nil
}

var gitObjectID = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

func (r *stackRepo) verifyBranch(name, tip string) error {
	if !gitObjectID.MatchString(tip) {
		return fmt.Errorf("invalid Git object ID for %s", name)
	}
	if checked, err := r.git("check-ref-format", "--branch", name); err != nil || checked != name {
		return fmt.Errorf("invalid branch name %q", name)
	}
	return nil
}

// Suppress configured refspecs, tag following and pruning. Preflight and
// conflict preparation need objects only. Sync also updates tracking refs.
func (r *stackRepo) fetch(heads map[string]string, tracking bool) error {
	var branches []string
	for branch, tip := range heads {
		if err := r.verifyBranch(branch, tip); err != nil {
			return err
		}
		branches = append(branches, branch)
	}
	sort.Strings(branches)
	args := []string{"fetch", "--no-recurse-submodules", "--no-tags", "--no-prune", "--no-write-fetch-head", "--refmap=", "--", r.remote}
	refs := []string{"ls-remote", "--refs", "--", r.remote}
	for _, branch := range branches {
		ref := "refs/heads/" + branch
		refs = append(refs, ref)
		if tracking {
			ref = "+" + ref + ":refs/remotes/" + r.remote + "/" + branch
		}
		args = append(args, ref)
	}
	if _, err := r.networkGit(args...); err != nil {
		return err
	}
	if !tracking {
		// Object-only fetches leave every ref (including FETCH_HEAD) intact.
		// Confirm the advertised heads and that we obtained each expected commit.
		raw, err := r.networkGit(refs...)
		if err != nil {
			return err
		}
		remote := make(map[string]string)
		for _, line := range strings.Split(string(raw), "\n") {
			if hash, ref, ok := strings.Cut(line, "\t"); ok {
				remote[strings.TrimPrefix(ref, "refs/heads/")] = hash
			}
		}
		for _, name := range branches {
			if remote[name] != heads[name] {
				return fmt.Errorf("remote %s changed (expected %s, found %s). Retry with a fresh plan", name, heads[name], remote[name])
			}
			if _, err := r.git("cat-file", "-e", heads[name]+"^{commit}"); err != nil {
				return err
			}
		}
		return nil
	}
	for _, name := range branches {
		actual, err := r.git("rev-parse", "--verify", "refs/remotes/"+r.remote+"/"+name)
		if err != nil {
			return err
		}
		if actual != heads[name] {
			return fmt.Errorf("remote %s changed (expected %s, fetched %s). Refresh and retry", name, heads[name], actual)
		}
	}
	return nil
}

func (r *stackRepo) gitPath(name string) (string, error) {
	return r.git("rev-parse", "--path-format=absolute", "--git-path", name)
}

func (r *stackRepo) worktrees() (map[string]string, error) {
	raw, err := r.raw(nil, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	var path string
	for _, field := range strings.Split(string(raw), "\x00") {
		if strings.HasPrefix(field, "worktree ") {
			path = strings.TrimPrefix(field, "worktree ")
		}
		if name, ok := strings.CutPrefix(field, "branch refs/heads/"); ok {
			owners[name] = path
		}
	}
	return owners, nil
}

func (r *stackRepo) idle() error {
	dir, err := r.git("rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_START", "rebase-merge", "rebase-apply", "sequencer", "index.lock", "tod-resolution.json"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return fmt.Errorf("unfinished operation in %s", name)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (r *stackRepo) safeCheckout(tip string) error {
	if err := r.idle(); err != nil {
		return err
	}
	status, err := r.git("status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("uncommitted changes in %s", r.dir)
	}
	if err := r.checkOverwrite(tip); err != nil {
		return err
	}
	return r.checkSwitch(tip)
}

// A dry-run of read-tree does not reliably detect ignored files. Check
// paths explicitly, including a file blocking a directory or vice versa.
func (r *stackRepo) checkOverwrite(tip string) error {
	return r.checkIgnoredChanges("diff", "--no-renames", "--name-only", "-z", "HEAD", tip, "--")
}

func (r *stackRepo) checkIgnoredChanges(args ...string) error {
	ignored, err := r.raw(nil, "ls-files", "--others", "--ignored", "--exclude-standard", "-z")
	if err != nil || len(ignored) == 0 {
		return err
	}
	changes, err := r.raw(nil, args...)
	if err != nil {
		return err
	}
	return checkObstructions(ignored, strings.Split(string(changes), "\x00"))
}

func checkObstructions(ignored []byte, paths []string) error {
	files := make(map[string]bool)
	dirs := make(map[string]bool)
	for _, name := range paths {
		files[name] = true
		for i := strings.LastIndexByte(name, '/'); i >= 0; i = strings.LastIndexByte(name[:i], '/') {
			dirs[name[:i]] = true
		}
	}
	for _, entry := range strings.Split(string(ignored), "\x00") {
		if entry == "" {
			continue
		}
		name := strings.TrimSuffix(entry, "/")
		for {
			if files[name] || dirs[name] && name == entry {
				return fmt.Errorf("ignored path %s would be overwritten", entry)
			}
			i := strings.LastIndexByte(name, '/')
			if i < 0 {
				break
			}
			name = name[:i]
		}
	}
	return nil
}

func (r *stackRepo) checkSwitch(tip string) error {
	_, err := r.git("read-tree", "--dry-run", "-m", "-u", "HEAD", tip)
	return err
}

func (r *stackRepo) switchTo(branch string) error {
	_, err := r.git("switch", "--no-recurse-submodules", "--no-overwrite-ignore", "--no-guess", "--", branch)
	return err
}

// Single-branch and shallow clones have an explicit list of tracked branches.
// Git needs a persistent fetch mapping to recognize the new upstream.
func (r *stackRepo) track(name string) error {
	specs, err := r.git("config", "--get-all", "remote."+r.remote+".fetch")
	if err != nil {
		return err
	}
	add := true
	for _, spec := range strings.Split(specs, "\n") {
		source, dest, _ := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		branch, ok := strings.CutPrefix(source, "refs/heads/")
		if !ok || strings.Contains(branch, "*") || dest != "refs/remotes/"+r.remote+"/"+branch || branch == name {
			add = false
			break
		}
	}
	if add {
		if _, err := r.git("remote", "set-branches", "--add", "--", r.remote, name); err != nil {
			return err
		}
	}
	_, err = r.git("branch", "--set-upstream-to=refs/remotes/"+r.remote+"/"+name, "--", name)
	return err
}

// Use compare-and-swap even for the current branch. Two-tree read-tree
// updates the index and working files without discarding intervening edits.
func (r *stackRepo) move(name, old, tip string, current bool) error {
	if current {
		if _, err := r.git("read-tree", "-m", "-u", old, tip); err != nil {
			return err
		}
	}
	_, err := r.git("update-ref", "--create-reflog", "-m", "tod pr: refresh from "+r.remote+"/"+name, "refs/heads/"+name, tip, old)
	if err != nil && current {
		_, restoreErr := r.git("read-tree", "-m", "-u", tip, old)
		return errors.Join(err, restoreErr)
	}
	return err
}

var simpleShellArg = regexp.MustCompile("^[a-zA-Z0-9_./@-]+$")

func shellArg(value string) string {
	if simpleShellArg.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
