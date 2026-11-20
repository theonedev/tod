package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The plan and its progress share an atomic file with the stack. Layers stay
// at their original boundaries until all updates and checkout restoration
// succeed. An abort therefore never has to reconstruct a fork from new tips.
type stackRun struct {
	ID                string
	Dir, Start        string
	Original, Planned stackTree
	Tips              map[string]string
	Steps             []stackStep
	Next              int
	Aborting          bool
	Undoing           string
	Worktrees         map[string]string
}

type stackStep struct {
	Branch, Parent, Fork string
	Dir, Owner           string
	// Onto is persisted before the first checkout. Result is persisted
	// before restoring the checkout or starting the next step.
	Onto, Action, Result string
	ConflictCommit       string
	ConflictPaths        []string
}

func (s *stackRepo) startRebase(member string, up, down bool) error {
	if err := requireIdle(s.dir); err != nil {
		return err
	}
	head, err := stackHead(s.dir)
	if err != nil {
		return err
	}
	if head == "" {
		return fmt.Errorf("a checked-out local branch with a commit is required")
	}
	if err := requireClean(s.dir, false); err != nil {
		return err
	}
	tips, err := localStackTips(s.dir)
	if err != nil {
		return err
	}
	tree, names, err := s.inspect(member, tips)
	if err != nil {
		return err
	}
	owners, err := worktreeOwners(s.dir)
	if err != nil {
		return err
	}
	planned := maps.Clone(s.Layers)
	for _, name := range names[1:] {
		planned[name] = tree[name]
	}
	r := &stackRun{Dir: s.dir, Start: head, Original: maps.Clone(s.Layers), Planned: planned, Tips: map[string]string{}}
	r.Tips[head] = tips[head]
	if r.Tips[head] == "" {
		return fmt.Errorf("starting branch %q has no commit", head)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	r.ID = hex.EncodeToString(nonce[:])
	descendants, ancestors := map[string]bool{}, map[string]bool{}
	tree.walk(member, func(name string) { descendants[name] = true })
	for name := member; name != ""; name = tree[name].Parent {
		ancestors[name] = true
	}
	predicted := maps.Clone(tips)
	for _, name := range names {
		if tree[name].Parent == "" || tree[name].Merged || (up && !descendants[name]) || (down && !ancestors[name]) {
			continue
		}
		parent := tree.destination(name)
		if tips[name] == "" || tips[parent] == "" {
			return fmt.Errorf("cannot rebase %q onto %q: restore the missing local branch", name, parent)
		}
		fork, err := replayFork(s.dir, tree, name, tips[name])
		if err != nil {
			// A child that was reset behind its destination can still
			// fast-forward, even if its original fork is no longer on it.
			if predicted[parent] == "" || !errors.Is(err, errStackBoundary) {
				return err
			}
			contained, gitErr := ancestor(s.dir, tips[name], predicted[parent])
			if gitErr != nil {
				return gitErr
			}
			if !contained {
				return err
			}
			fork = tips[name]
		}
		r.Tips[name], r.Tips[parent] = tips[name], tips[parent]
		owner, err := owners.unique(name)
		if err != nil {
			return err
		}
		step := stackStep{Branch: name, Parent: parent, Fork: fork, Owner: owner}
		predicted[name] = ""
		action := "replay"
		if onto := predicted[parent]; onto != "" {
			action, err = stackRebaseAction(s.dir, tips[name], onto, fork)
			if err != nil {
				return err
			}
			switch action {
			case "keep":
				predicted[name] = tips[name]
			case "move":
				predicted[name] = onto
			}
		}
		dir := owner
		if dir == "" {
			dir = s.dir
		}
		if err := s.checkWorktree(dir, name); err != nil {
			return err
		}
		if err := requireIdle(dir); err != nil {
			return fmt.Errorf("branch %q in %s: %w", name, dir, err)
		}
		if action != "keep" {
			if err := requireClean(dir, true); err != nil {
				return fmt.Errorf("branch %q in %s: %w", name, dir, err)
			}
			replayRange := ""
			if action == "replay" {
				replayRange = fork + ".." + tips[name]
			}
			if err := protectStackFiles(dir, []string{tips[name], tips[parent]}, replayRange); err != nil {
				return err
			}
		}
		step.Dir = dir
		r.Steps = append(r.Steps, step)
	}
	r.Worktrees = map[string]string{r.Dir: ""}
	for _, step := range r.Steps {
		r.Worktrees[step.Dir] = ""
	}
	for dir := range r.Worktrees {
		gitDir, err := stackGit(dir, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return err
		}
		r.Worktrees[dir] = gitDir
	}
	s.Run = r
	if err := s.checkpoint(); err != nil {
		return err
	}
	return s.advance()
}

// Git keeps a linked worktree's private Git directory stable when it moves.
// Its gitdir file points to the new checkout, including during a rebase.
func (s *stackRepo) refreshWorktrees() error {
	r := s.Run
	locations := make(map[string]string, len(r.Worktrees))
	for oldDir, gitDir := range r.Worktrees {
		data, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
		if os.IsNotExist(err) {
			continue // The main worktree has no gitdir backlink.
		}
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(filepath.Dir(strings.TrimSpace(string(data))))
		if dir == oldDir {
			continue
		}
		actual, err := stackGit(dir, "rev-parse", "--absolute-git-dir")
		if err != nil || filepath.Clean(actual) != filepath.Clean(gitDir) {
			return fmt.Errorf("cannot locate original worktree %s using %s", oldDir, gitDir)
		}
		locations[oldDir] = dir
	}
	if len(locations) == 0 {
		return nil
	}
	if dir, moved := locations[r.Dir]; moved {
		r.Dir = dir
	}
	for i := range r.Steps {
		step := &r.Steps[i]
		if dir, moved := locations[step.Dir]; moved {
			step.Dir = dir
		}
		if dir, moved := locations[step.Owner]; moved {
			step.Owner = dir
		}
	}
	worktrees := make(map[string]string, len(r.Worktrees))
	for oldDir, gitDir := range r.Worktrees {
		dir := oldDir
		if moved, ok := locations[oldDir]; ok {
			dir = moved
		}
		worktrees[dir] = gitDir
	}
	r.Worktrees = worktrees
	return s.save()
}

func (r *stackRun) current() *stackStep {
	if r.Next < len(r.Steps) {
		return &r.Steps[r.Next]
	}
	return nil
}

func (r *stackRun) expectedTips() map[string]string {
	tips := maps.Clone(r.Tips)
	for _, step := range r.Steps {
		if step.Result != "" {
			tips[step.Branch] = step.Result
		}
	}
	return tips
}

func stackRebaseAction(dir, tip, onto, fork string) (string, error) {
	contained, err := ancestor(dir, tip, onto)
	if err != nil {
		return "", err
	}
	if tip == onto {
		return "keep", nil
	}
	if contained {
		return "move", nil
	}
	onPath, err := firstParent(dir, onto, tip)
	if err != nil {
		return "", err
	}
	if onPath {
		within, err := firstParent(dir, fork, onto)
		if err != nil {
			return "", err
		}
		if within {
			return "keep", nil
		}
	}
	return "replay", nil
}

func (r *stackRun) marker() string { return "tod-stack-" + r.ID }

// A native rebase can leave HEAD detached while the branch ref still points
// at its old tip. Verify Git's own state before continuing or aborting it.
func (r *stackRun) activeRebase(step *stackStep) (bool, error) {
	op, err := gitOperation(step.Dir)
	if err != nil || op == "" {
		return false, err
	}
	if op == "rebase-merge" || op == "rebase-apply" {
		path, err := stackGit(step.Dir, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return false, err
		}
		want := map[string]string{"head-name": "refs/heads/" + step.Branch, "orig-head": r.Tips[step.Branch], "onto": step.Onto}
		match := step.Action == "replay" && step.Result == ""
		for key, value := range want {
			data, err := os.ReadFile(filepath.Join(path, op, key))
			if err != nil || strings.TrimSpace(string(data)) != value {
				match = false
			}
		}
		if match {
			return true, nil
		}
	}
	return false, fmt.Errorf("unexpected Git operation %s for %q in %s", op, step.Branch, step.Dir)
}

// Validate all participating refs and worktree ownership, including branches
// yet to be processed. Never roll back a subsequent user commit or checkout.
func (s *stackRepo) verifyRun() error {
	r := s.Run
	for name, layer := range r.Original {
		if actual, ok := s.Layers[name]; !ok || actual != layer {
			return fmt.Errorf("stack relationship changed for %q", name)
		}
	}
	for name := range s.Layers {
		if _, ok := r.Original[name]; !ok {
			return fmt.Errorf("new stack relationship for %q during rebase", name)
		}
	}
	if err := s.checkWorktree(r.Dir, r.Start); err != nil {
		return err
	}
	owners, err := worktreeOwners(r.Dir)
	if err != nil {
		return err
	}
	current := r.current()
	active := current != nil && current.Onto != ""
	tips, err := localStackTips(r.Dir)
	if err != nil {
		return err
	}
	for name, want := range r.expectedTips() {
		got := tips[name]
		if got != want {
			return fmt.Errorf("branch %q moved unexpectedly (expected %s, found %s); recovery state retained", name, want, got)
		}
	}
	head, err := stackHead(r.Dir)
	if err != nil {
		return err
	}
	temporary := active && current.Dir == r.Dir
	if head != r.Start && !(temporary && (head == current.Branch || head == "")) {
		return fmt.Errorf("expected checkout %q in worktree %s, found %q", r.Start, r.Dir, head)
	}
	startOwner, err := owners.unique(r.Start)
	if err != nil {
		return err
	}
	if owner := startOwner; owner != "" && owner != r.Dir {
		return fmt.Errorf("starting branch %q is now checked out in %s, expected %s", r.Start, owner, r.Dir)
	}
	for i := range r.Steps {
		step := &r.Steps[i]
		owner, err := owners.unique(step.Branch)
		if err != nil {
			return err
		}
		if step.Owner != "" && step.Dir != r.Dir {
			if err := s.checkWorktree(step.Dir, step.Branch); err != nil {
				return err
			}
		}
		if active && step == current {
			native, err := r.activeRebase(step)
			if err != nil {
				return fmt.Errorf("branch %q in %s: %w", step.Branch, step.Dir, err)
			}
			if native && owner == step.Dir {
				continue
			}
			if head == "" && step.Dir == r.Dir {
				return fmt.Errorf("unexpected detached checkout for %q in %s", step.Branch, step.Dir)
			}
			if step.Owner == "" && owner == r.Dir {
				continue
			}
		}
		if temporary && step.Branch == r.Start && owner == "" {
			continue
		}
		if owner != step.Owner {
			return fmt.Errorf("worktree ownership changed for %q (expected %q, found %q)", step.Branch, step.Owner, owner)
		}
		if step.Owner != "" && step.Owner != r.Dir {
			head, err := stackHead(step.Dir)
			if err != nil || head != step.Branch {
				return fmt.Errorf("worktree %s for branch %q is unavailable or has changed checkout", step.Dir, step.Branch)
			}
		}
	}
	return nil
}

// The reflog marker identifies the write even if tod crashed between Git
// moving the branch and recording its result. Without proof keep the plan.
func (s *stackRepo) reconcile() error {
	r := s.Run
	step := r.current()
	if step == nil || step.Onto == "" || step.Result != "" {
		return nil
	}
	tip, err := branchTip(r.Dir, step.Branch)
	if err != nil || tip == r.Tips[step.Branch] {
		return err
	}
	return s.recordResult(step, tip, true)
}

func (s *stackRepo) recordResult(step *stackStep, tip string, interrupted bool) error {
	r := s.Run
	old := r.Tips[step.Branch]
	valid := tip != ""
	if valid {
		switch step.Action {
		case "keep":
			valid = tip == old
		case "move":
			valid = tip == step.Onto
		case "replay":
			var err error
			valid, err = firstParent(r.Dir, step.Onto, tip)
			if err != nil {
				return err
			}
		}
	}
	if valid && tip != old {
		log, err := stackGit(r.Dir, "reflog", "show", "-2", "--format=%H%x00%gs", "refs/heads/"+step.Branch)
		if err != nil {
			return err
		}
		// A completed command can report success in a clone with reflogs
		// disabled. After interruption we need proof of who moved the ref.
		if log != "" || interrupted {
			last, previous, _ := strings.Cut(log, "\n")
			id, message, _ := strings.Cut(last, "\x00")
			switch step.Action {
			case "move":
				valid = id == tip && message == r.marker()+": updating HEAD"
			case "replay":
				valid = id == tip && strings.HasPrefix(message, r.marker()+" (finish):")
				if !valid && interrupted {
					// Git can finish the recorded rebase when the user runs
					// --skip or --continue directly in the conflict worktree.
					// Its finish record must connect our original tip to the
					// saved destination, with no subsequent branch updates.
					previousTip, _, _ := strings.Cut(previous, "\x00")
					valid = id == tip && previousTip == old &&
						message == "rebase (finish): refs/heads/"+step.Branch+" onto "+step.Onto
				}
			}
		}
	}
	if !valid {
		return fmt.Errorf("cannot identify the change to %q in %s; recovery state retained", step.Branch, step.Dir)
	}
	step.Result = tip
	if err := s.save(); err != nil {
		return fmt.Errorf("could not record the update of %q in %s: %w; run tod stack rebase --continue or tod stack rebase --abort", step.Branch, step.Dir, err)
	}
	return nil
}

func (s *stackRepo) restoreStart() error {
	r := s.Run
	head, err := stackHead(r.Dir)
	if err != nil || head == r.Start {
		return err
	}
	if err := requireIdle(r.Dir); err != nil {
		return err
	}
	if err := requireClean(r.Dir, false); err != nil {
		return err
	}
	return stackCheckout(r.Dir, r.Start)
}

func (s *stackRepo) advance() error {
	r := s.Run
	if r.Aborting {
		return fmt.Errorf("rollback in progress; run tod stack rebase --abort")
	}
	if err := s.refreshWorktrees(); err != nil {
		return err
	}
	if err := s.reconcile(); err != nil {
		return err
	}
	for {
		if err := s.verifyRun(); err != nil {
			return err
		}
		step := r.current()
		if step == nil {
			break
		}
		if step.Onto == "" {
			step.Onto = r.expectedTips()[step.Parent]
			var err error
			step.Action, err = stackRebaseAction(r.Dir, r.Tips[step.Branch], step.Onto, step.Fork)
			if err != nil {
				return err
			}
			if err := s.save(); err != nil {
				return err
			}
		}
		if step.Result == "" {
			if err := s.updateStep(step); err != nil {
				return err
			}
			tip, err := branchTip(r.Dir, step.Branch)
			if err != nil {
				return err
			}
			if err := s.recordResult(step, tip, false); err != nil {
				return err
			}
		}
		if err := s.verifyRun(); err != nil {
			return err
		}
		if err := s.restoreStart(); err != nil {
			return err
		}
		r.Next++
		if err := s.save(); err != nil {
			return err
		}
	}
	if err := s.restoreStart(); err != nil {
		return err
	}
	for _, step := range r.Steps {
		layer := r.Planned[step.Branch]
		layer.Fork, layer.ForkParent = step.Onto, step.Parent
		r.Planned[step.Branch] = layer
	}
	s.Layers, s.Run = r.Planned, nil
	return s.checkpoint()
}

func (s *stackRepo) updateStep(step *stackStep) error {
	r := s.Run
	native, err := r.activeRebase(step)
	if err != nil {
		return err
	}
	if step.Action == "keep" {
		return nil
	}
	if !native {
		if err := requireClean(step.Dir, true); err != nil {
			return err
		}
	}
	tip := r.Tips[step.Branch]
	replayRange := ""
	if step.Action == "replay" {
		replayRange = step.Fork + ".." + tip
	}
	if err := protectStackFiles(step.Dir, []string{step.Onto, tip}, replayRange); err != nil {
		return err
	}
	if !native {
		head, err := stackHead(step.Dir)
		if err != nil {
			return err
		}
		if head != step.Branch {
			if step.Owner != "" {
				return fmt.Errorf("branch %q no longer checked out in %s", step.Branch, step.Dir)
			}
			if err := stackCheckout(step.Dir, step.Branch); err != nil {
				return err
			}
		}
	}
	args := []string{"reset", "--keep", step.Onto}
	if native {
		args = []string{"-c", "core.editor=true", "rebase", "--continue"}
	} else if step.Action == "replay" {
		args = []string{"rebase", "--onto", step.Onto, step.Fork, step.Branch}
	}
	if err := runStackGitAction(step.Dir, r.marker(), args...); err != nil {
		files, _ := stackGit(step.Dir, "diff", "--name-only", "--diff-filter=U")
		if files != "" {
			commit, err := stackGit(step.Dir, "rev-parse", "REBASE_HEAD")
			if err != nil {
				return err
			}
			if commit != step.ConflictCommit {
				paths, err := stackGit(step.Dir, "diff", "--no-renames", "--name-only", "-z", "HEAD", "--")
				if err != nil {
					return err
				}
				step.ConflictCommit = commit
				step.ConflictPaths = strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00")
				if err := s.save(); err != nil {
					return err
				}
			}
			return fmt.Errorf("rebase conflict on branch %q in %s:\n%s\nresolve and stage the files there, then run tod stack rebase --continue or tod stack rebase --abort",
				step.Branch, step.Dir, files)
		}
		return fmt.Errorf("updating branch %q in %s: %w; run tod stack rebase --continue or tod stack rebase --abort", step.Branch, step.Dir, err)
	}
	return nil
}

func (s *stackRepo) abort() error {
	r := s.Run
	if err := s.refreshWorktrees(); err != nil {
		return err
	}
	if r.Undoing != "" {
		// If Git finished a rollback before the journal was saved, the
		// expected original tip is already restored. Never reset it again.
		for i := range r.Steps {
			step := &r.Steps[i]
			if step.Branch != r.Undoing {
				continue
			}
			tip, err := branchTip(r.Dir, step.Branch)
			if err != nil {
				return err
			}
			if tip == r.Tips[step.Branch] {
				step.Result, step.Onto, r.Undoing = "", "", ""
				if err := s.save(); err != nil {
					return err
				}
			}
		}
	}
	if err := s.reconcile(); err != nil {
		return err
	}
	if err := s.verifyRun(); err != nil {
		return err
	}
	r.Aborting = true
	if err := s.save(); err != nil {
		return err
	}
	if step := r.current(); step != nil && step.Onto != "" {
		native, err := r.activeRebase(step)
		if err != nil {
			return err
		}
		if native {
			// A native abort resets tracked files as well as the index.
			// Preserve edits made to unrelated files while resolving conflicts.
			if step.ConflictCommit != "" {
				paths, err := stackGit(step.Dir, "diff", "--no-renames", "--name-only", "-z", "HEAD", "--")
				if err != nil {
					return err
				}
				for _, path := range strings.Split(paths, "\x00") {
					if path != "" && !slices.Contains(step.ConflictPaths, path) {
						return fmt.Errorf("aborting %q in %s would discard subsequent edits to %q; preserve them before retrying", step.Branch, step.Dir, path)
					}
				}
			}
			if err := protectStackFiles(step.Dir, []string{r.Tips[step.Branch]}, ""); err != nil {
				return err
			}
			if _, err := stackGit(step.Dir, "rebase", "--abort"); err != nil {
				return err
			}
		}
		if err := s.restoreStart(); err != nil {
			return err
		}
	}
	for i := len(r.Steps) - 1; i >= 0; i-- {
		step := &r.Steps[i]
		if step.Result == "" {
			continue
		}
		if err := s.verifyRun(); err != nil {
			return err
		}
		old := r.Tips[step.Branch]
		if old != step.Result {
			r.Undoing = step.Branch
			if err := s.save(); err != nil {
				return err
			}
			if step.Owner == "" {
				if _, err := stackGit(r.Dir, "update-ref", "refs/heads/"+step.Branch, old, step.Result); err != nil {
					return err
				}
			} else {
				if err := requireIdle(step.Dir); err != nil {
					return err
				}
				if err := requireClean(step.Dir, true); err != nil {
					return err
				}
				if err := protectStackFiles(step.Dir, []string{old}, ""); err != nil {
					return err
				}
				if _, err := stackGit(step.Dir, "reset", "--keep", old); err != nil {
					return err
				}
			}
		}
		step.Result, step.Onto, r.Undoing = "", "", ""
		if err := s.save(); err != nil {
			return err
		}
	}
	if err := s.restoreStart(); err != nil {
		return err
	}
	s.Run = nil
	return s.checkpoint()
}
