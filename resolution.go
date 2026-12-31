package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// Keep the wire payload separate from the public result. Tokens, stages and
// submitted files belong only in the current worktree's private state.
type resolutionSummary struct {
	Reference    string `json:"reference"`
	Status       string `json:"status"`
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
	SourceHead   string `json:"sourceHead"`
	TargetHead   string `json:"targetHead"`
	NewHead      string `json:"newHead,omitempty"`
	Commit       string `json:"commit,omitempty"`
	NextCommand  string `json:"nextCommand,omitempty"`
	diagnostics
}

type sourceResolution struct {
	resolutionSummary
	Conflict *conflict `json:"conflict,omitempty"`
}

func (s sourceResolution) step() rebaseStep {
	return rebaseStep{s.Reference, s.SourceBranch, s.TargetBranch, s.SourceHead, s.TargetHead}
}

type resolutionState struct {
	rebaseOperation
	Branch    string             `json:"branch"`
	Head      string             `json:"head"`
	Current   sourceResolution   `json:"current"`
	Answers   []answer           `json:"answers"`
	Pending   *answer            `json:"pending,omitempty"`
	Completed *resolutionSummary `json:"completed,omitempty"`
	Installed bool               `json:"installed"`
	path      string
}

func (s *resolutionState) save(create bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "tod-resolution-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = errors.Join(json.NewEncoder(tmp).Encode(s), tmp.Close()); err != nil {
		return err
	}
	if create {
		// Exclusive creation also protects against two simultaneous preparations.
		if err = os.Link(tmp.Name(), s.path); errors.Is(err, os.ErrExist) {
			return fmt.Errorf("a resolution is already active in this worktree")
		}
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

func (f *rebaseFlow) summarize(s *sourceResolution) {
	summary := s.resolutionSummary
	if s.Conflict != nil {
		summary.Commit = s.Conflict.Commit
		summary.Paths = s.Conflict.paths()
	}
	f.result.PendingResolution = &summary
}

func (f *rebaseFlow) paused() error {
	s := f.result.PendingResolution
	s.NextCommand = "tod pr rebase --continue"
	return fmt.Errorf("paused at %s (%s → %s), commit %s. Edit %s, then run %s or cancel with tod pr rebase --abort", s.Reference, s.SourceBranch, s.TargetBranch, s.Commit, strings.Join(s.Paths, ", "), s.NextCommand)
}

func (r *stackRepo) checkIgnored(c *conflict) error {
	data, err := r.raw(nil, "ls-files", "--others", "--ignored", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	return checkObstructions(data, c.managed())
}

func (f *rebaseFlow) prepare(s *sourceResolution) error {
	f.summarize(s)
	if s.Status != "CONFLICTS" || s.Conflict == nil {
		f.unsupported(s.Reference, s.SourceBranch, s.TargetBranch, s.diagnostics)
		return fmt.Errorf("no editable conflict for %s", s.Reference)
	}
	if err := f.startEditing(s); err != nil {
		f.result.PendingResolution.NextCommand = f.op.retry()
		return fmt.Errorf("cannot prepare %s (%s → %s): %w. Retry in a safe checkout with %s", s.Reference, s.SourceBranch, s.TargetBranch, err, f.op.retry())
	}
	return f.paused()
}

func (f *rebaseFlow) startEditing(s *sourceResolution) error {
	r := f.repo
	if r == nil {
		return fmt.Errorf("no matching project remote for %s", f.op.Project)
	}
	if err := r.idle(); err != nil {
		return err
	}
	if err := r.fetch(map[string]string{s.SourceBranch: s.SourceHead, s.TargetBranch: s.TargetHead}, false); err != nil {
		return err
	}
	if err := r.safeCheckout(s.TargetHead); err != nil {
		return err
	}
	if err := r.validateConflict(s.Conflict, s.TargetHead); err != nil {
		return err
	}
	if err := r.checkIgnored(s.Conflict); err != nil {
		return err
	}
	branch, err := r.branch()
	if err != nil {
		return err
	}
	head, err := r.git("rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	path, err := r.gitPath("tod-resolution.json")
	if err != nil {
		return err
	}
	state := &resolutionState{rebaseOperation: f.op, Branch: branch, Head: head, Current: *s, path: path}
	if err = state.save(true); err != nil {
		return err
	}
	if _, err = r.git("switch", "--no-recurse-submodules", "--detach", "--no-overwrite-ignore", s.TargetHead); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	if err = f.install(s.Conflict); err != nil {
		return errors.Join(err, r.restore(state))
	}
	state.Installed = true
	return state.save(false)
}

func (r *stackRepo) checkEditing(s *resolutionState) error {
	branch, err := r.branch()
	if err != nil {
		return err
	}
	head, err := r.git("rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if branch != "" || head != s.Current.TargetHead {
		return fmt.Errorf("expected detached HEAD at %s. Restore the resolution checkout first", s.Current.TargetHead)
	}
	return r.checkEdits(s.Current.Conflict, s.Installed)
}

func (r *stackRepo) checkSubmittedEdits(s *resolutionState) error {
	if err := r.checkEditing(s); err != nil {
		return err
	}
	actual, err := r.readAnswer(s.Current.Conflict)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(actual, s.Pending) {
		return fmt.Errorf("files changed during submission. Save the new edits before cleanup")
	}
	return nil
}

func (r *stackRepo) restore(s *resolutionState) error {
	if err := r.checkEditing(s); err != nil {
		return err
	}
	destination := s.Head
	if s.Branch != "" {
		tip, err := r.tip(s.Branch)
		if err != nil {
			return err
		}
		if tip == "" {
			return fmt.Errorf("starting branch %s is missing. Saved state retained", s.Branch)
		}
		// Preserve commits made on the starting branch while HEAD was detached.
		destination = tip
		owners, err := r.worktrees()
		if err != nil {
			return err
		}
		if owner := owners[s.Branch]; owner != "" {
			return fmt.Errorf("starting branch %s checked out at %s", s.Branch, owner)
		}
	}
	if err := r.checkOverwrite(destination); err != nil {
		return err
	}
	// A failed switch can be retried without resubmitting an answer.
	s.Installed = false
	if err := s.save(false); err != nil {
		return err
	}
	if err := r.clearEdits(s.Current.Conflict); err != nil {
		return err
	}
	if err := r.checkSwitch(destination); err != nil {
		return err
	}
	if s.Branch == "" {
		if _, err := r.git("switch", "--no-recurse-submodules", "--detach", "--no-overwrite-ignore", s.Head); err != nil {
			return err
		}
	} else if err := r.switchTo(s.Branch); err != nil {
		return err
	}
	return os.Remove(s.path)
}

func (f *rebaseFlow) resume(abort bool) error {
	r, err := localRepo(workingDirOf(f.cmd))
	if err != nil {
		return err
	}
	path, err := r.gitPath("tod-resolution.json")
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fmt.Errorf("no saved resolution in this worktree")
	}
	if err != nil {
		return err
	}
	state := &resolutionState{path: path}
	if err = json.Unmarshal(data, state); err != nil {
		return err
	}
	f.op = state.rebaseOperation
	f.summarize(&state.Current)
	f.result.Completed = state.Completed
	if abort {
		if err = r.restore(state); err != nil {
			return err
		}
		f.result.PendingResolution.Status = "ABORTED"
		return nil
	}
	if config.ServerUrl != state.Server {
		return fmt.Errorf("saved resolution belongs to %s", state.Server)
	}
	f.repo, err = matchingRepo(r.dir, state.Project)
	if err != nil {
		return err
	}
	if f.repo == nil {
		return fmt.Errorf("no matching remote for %s on %s", state.Project, state.Server)
	}
	if state.Completed != nil {
		return f.finish(state)
	}
	if !state.Installed {
		return fmt.Errorf("preparation was interrupted. Save edits, run tod pr rebase --abort and restart with %s", state.retry())
	}
	if err = f.repo.checkEditing(state); err != nil {
		return err
	}
	return f.submit(state)
}

func (f *rebaseFlow) submit(s *resolutionState) error {
	current := s.Current
	a, err := f.repo.readAnswer(current.Conflict)
	if err != nil {
		return err
	}
	if s.Pending != nil {
		// A lost response could mean publication. Check both live inputs
		// before considering any retry, even if the user's edits changed.
		pr, e := getPullRequestDetail(current.Reference, false)
		if e != nil {
			return e
		}
		if !pr.openIn(s.Project) || pr.source(current.Reference) != current.step() {
			return s.stale(fmt.Errorf("PR or branch tips changed after submission. Check OneDev for a possible publication"))
		}
	}
	s.Pending = a
	if err = s.save(false); err != nil {
		return err
	}
	query := url.Values{
		"reference":            {s.Selected},
		"scope":                {string(s.Scope)},
		"conflictingReference": {current.Reference},
	}
	data, err := postJSON("resolve-pull-request-rebase-conflicts", query, map[string]any{
		"resolutions": append(s.Answers, *a),
	})
	if err != nil {
		return s.stale(err)
	}
	var next sourceResolution
	if err = json.Unmarshal(data, &next); err != nil {
		return err
	}
	if next.step() != current.step() {
		return s.stale(fmt.Errorf("resolution inputs changed"))
	}
	switch next.Status {
	case "COMPLETED":
		s.Completed = &next.resolutionSummary
		f.result.Completed = s.Completed
		f.result.PendingResolution = nil
		if err = s.save(false); err != nil {
			return fmt.Errorf("published %s but could not record completion: %w", current.Reference, err)
		}
		return f.finish(s)
	case "CONFLICTS":
		if err = f.repo.checkSubmittedEdits(s); err != nil {
			return err
		}
		if err = f.repo.validateConflict(next.Conflict, current.TargetHead); err != nil {
			return err
		}
		if err = f.repo.checkIgnored(next.Conflict); err != nil {
			return err
		}
		s.Installed = false
		if err = s.save(false); err != nil {
			return err
		}
		if err = f.repo.clearEdits(current.Conflict); err != nil {
			return err
		}
		s.Current = next
		s.Answers = append(s.Answers, *a)
		s.Pending = nil
		if err = s.save(false); err != nil {
			return err
		}
		if err = f.install(next.Conflict); err != nil {
			return err
		}
		s.Installed = true
		if err = s.save(false); err != nil {
			return err
		}
		f.summarize(&next)
		return f.paused()
	case "UNSUPPORTED":
		f.summarize(&next)
		f.unsupported(next.Reference, next.SourceBranch, next.TargetBranch, next.diagnostics)
		return s.stale(fmt.Errorf("unsupported rebase: %s", next.Reason))
	default:
		return fmt.Errorf("unexpected resolution status %q. Edits retained", next.Status)
	}
}

func (s *resolutionState) stale(err error) error {
	return fmt.Errorf("%w. Edits retained. If inputs are stale, save edits, run tod pr rebase --abort and restart with %s", err, s.retry())
}

func (f *rebaseFlow) finish(s *resolutionState) error {
	completed := s.Completed
	f.result.PendingResolution = nil
	if s.Scope == single {
		status := "updated"
		if completed.NewHead == s.Current.SourceHead {
			status = "unchanged"
		}
		f.result.Steps = []stepOutcome{{
			Reference: completed.Reference, Source: completed.SourceBranch, Target: completed.TargetBranch,
			OldHead: s.Current.SourceHead, NewHead: &completed.NewHead, Status: status,
		}}
	}
	var err error
	if s.Installed {
		err = f.repo.checkSubmittedEdits(s)
	}
	if err == nil {
		err = f.repo.restore(s)
	}
	if err != nil {
		return fmt.Errorf("published %s but could not restore the checkout: %w. Save unrelated work and retry cleanup with tod pr rebase --continue", completed.Reference, err)
	}
	if s.Scope == single {
		return f.sync()
	}
	if err := f.execute(s.Selected, false); err != nil {
		if f.result.PendingResolution != nil || f.result.Sync != nil {
			return err
		}
		return fmt.Errorf("published %s. Follow-up failed: %w. Restart with %s", completed.Reference, err, s.retry())
	}
	return nil
}
