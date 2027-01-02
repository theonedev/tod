package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Walk back from the local tip, stopping at the first published parent.
// A merge in the unpublished range could bring in unrelated commits or
// lose a merge resolution if replayed as a linear series.
func (r *stackRepo) localRebaseBase(pr prDetail, tip string) (string, error) {
	history, err := r.git("rev-list", "--first-parent", "--parents", pr.HeadCommitHash+".."+tip, "--")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(history, "\n") {
		commit, parent, ok := strings.Cut(line, " ")
		if !ok {
			break
		}
		if strings.Contains(parent, " ") {
			return "", fmt.Errorf("cannot replay local merge commit %s", commit)
		}
		if pr.hasPublishedHead(parent) {
			return parent, nil
		}
	}
	return "", fmt.Errorf("no verified published head of %s at the base of the local commits", pr.Reference)
}

// Rebase other branches in their own worktrees so the starting checkout
// (including detached HEAD or uncommitted edits) stays untouched.
func (r *stackRepo) rebaseLocal(u branchUpdate, current bool) (err error) {
	work := *r
	paused := false
	if !current {
		work.dir, err = os.MkdirTemp("", "tod-rebase-*")
		if err != nil {
			return err
		}
		if _, err := r.git("worktree", "add", "--", work.dir, u.step.Source); err != nil {
			os.Remove(work.dir)
			return err
		}
		defer func() {
			if !paused {
				_, cleanup := r.git("worktree", "remove", "--", work.dir)
				err = errors.Join(err, cleanup)
			}
		}()
	}
	// Worktree creation can run checkout hooks. Verify the branch again
	// before asking Git to rewrite it.
	branch, err := work.branch()
	if err != nil {
		return err
	}
	before, err := work.inspect(u.step.Source)
	if err != nil {
		return err
	}
	if branch != u.step.Source || before != u.before {
		return errors.New("local branch or upstream changed before rebase")
	}
	state, err := work.gitPath("rebase-merge")
	if err != nil {
		return err
	}
	// Keep Git configuration from moving other branches or stashing edits.
	_, err = work.git("-c", "rebase.updateRefs=false", "-c", "rebase.autoSquash=false",
		"rebase", "--merge", "--no-autostash", "--no-fork-point", "--onto", u.step.SourceTip, u.rebaseBase)
	if err == nil {
		return nil
	}
	if _, statErr := os.Stat(state); os.IsNotExist(statErr) {
		return err
	}
	paused = true
	hint := fmt.Sprintf("In %s, resolve and stage conflicts, then run git rebase --continue or git rebase --abort", shellArg(work.dir))
	if !current {
		hint += ". Afterwards, from the original checkout run git worktree remove " + shellArg(work.dir)
	}
	return fmt.Errorf("%w\n%s", err, hint)
}
