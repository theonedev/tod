package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"
)

type prDetail struct {
	Reference, Status, SourceProject, TargetProject, SourceBranch, TargetBranch string
	HeadCommitHash, TargetHeadCommitHash                                        string
	Updates                                                                     []struct{ HeadCommitHash string }
	Stack                                                                       *stackSummary
	HasMergeConflicts                                                           bool
}

func (pr prDetail) openIn(project string) bool {
	return strings.HasPrefix(pr.Status, "OPEN") && pr.SourceProject == project && pr.TargetProject == project
}

func (pr prDetail) source(ref string) rebaseStep {
	return rebaseStep{ref, pr.SourceBranch, pr.TargetBranch, pr.HeadCommitHash, pr.TargetHeadCommitHash}
}

func (r *stackRepo) verifiedPR(step rebaseStep) (prDetail, error) {
	pr, err := getPullRequestDetail(step.Reference, false)
	if err != nil {
		return prDetail{}, err
	}
	if !pr.openIn(r.project) || pr.source(step.Reference) != step {
		return prDetail{}, fmt.Errorf("branch data changed for %s (%s). Refresh and retry", step.Reference, step.Source)
	}
	return pr, nil
}

func (pr prDetail) hasPublishedHead(tip string) bool {
	for _, update := range pr.Updates {
		if update.HeadCommitHash == tip {
			return true
		}
	}
	return false
}

type branchResult struct {
	Branch  string  `json:"branch"`
	OldHead *string `json:"oldHead"`
	NewHead *string `json:"newHead"`
	Action  string  `json:"action"`
	Reason  string  `json:"reason,omitempty"`
}

type syncResult struct {
	Project  string         `json:"project"`
	Selected string         `json:"selected"`
	Scope    stackScope     `json:"scope"`
	Checkout *string        `json:"checkout"`
	Branches []branchResult `json:"branches"`
	Error    string         `json:"error,omitempty"`
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

var prCheckoutCmd = &cobra.Command{
	Use:   "checkout <pr>",
	Short: "Check out a PR and optionally prepare related tracking branches",
	Long: `Check out the selected PR's source branch. For closed PRs and fork PRs
viewed from the target project, check out the recorded commit in detached
HEAD mode. With --for-write, check write permission in the source project
and use the source branch, switching the remote to that project if needed.

Use --parents, --subtree or --all for an open same-project PR in a stack.
Prepare safe branches even if others are blocked and switch to the selected
source if safe. A scoped checkout never repoints the remote.`,
	Example: `  tod pr checkout 102
  tod pr checkout team/app#102 --for-write
  tod pr checkout 102 --parents --for-write`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSync(cmd, args, true)
	},
}

var prSyncCmd = &cobra.Command{
	Use:   "sync [pr]",
	Short: "Refresh existing local PR sources, preserving the current checkout",
	Long: `Refresh the existing local source of an open same-project PR. Omit the PR
to use the current source branch. Use --parents, --subtree or --all to
include related PRs in a stack. Safe branches proceed even if others are
blocked. Keep the current branch or detached HEAD.

With --rebase-local, replay a linear series of local commits after the
nearest published head of the same PR onto its latest head. This rewrites
local commits without pushing or stashing. On conflict, use git rebase
--continue or git rebase --abort in the reported worktree.`,
	Example: `  tod pr sync
  tod pr sync --rebase-local
  tod pr sync 102 --subtree`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runSync(cmd, args, false)
	},
}

func runSync(cmd *cobra.Command, args []string, checkout bool) error {
	ref, current, err := selectedPR(cmd, args)
	if err != nil {
		return err
	}
	if current == "" {
		return errNoCurrentProject
	}
	forWrite, _ := cmd.Flags().GetBool("for-write")
	result, err := syncPRs(cmd, ref, current, requestedScope(cmd), checkout, forWrite)
	if result != nil {
		if wantsJSON(cmd) {
			return writeJSONResult(cmd, result, err)
		}
		result.print(cmd.OutOrStdout(), cmd.Name())
	}
	return err
}

func syncPRs(cmd *cobra.Command, ref, current string, scope stackScope, checkout, forWrite bool) (*syncResult, error) {
	var project, selected string
	var sources []rebaseStep
	dir := workingDirOf(cmd)
	if scope == single {
		pr, err := getPullRequestDetail(ref, forWrite)
		if err != nil {
			return nil, err
		}
		if !pr.openIn(pr.TargetProject) {
			if !checkout {
				return nil, fmt.Errorf("sync requires an open pull request within the same project")
			}
			return pr.checkoutHead(cmd, current, forWrite)
		}
		project, selected = pr.TargetProject, pr.Reference
		sources = []rebaseStep{pr.source(selected)}
	} else {
		s, _, err := getStack(ref)
		if err != nil {
			return nil, err
		}
		sources, err = s.sources(scope)
		if err != nil {
			return nil, err
		}
		if !s.matchesSelection(ref) {
			return nil, fmt.Errorf("stack selection changed to %s in %s. Refresh and retry", s.Selected, s.Project)
		}
		project, selected = s.Project, s.Selected
		if forWrite {
			// All members share the selected PR's source project.
			pr, err := getPullRequestDetail(selected, true)
			if err != nil {
				return nil, err
			}
			if !s.matchesDetail(pr, sources) {
				return nil, fmt.Errorf("the selected PR or stack changed. Refresh and retry")
			}
		}
	}
	repo, err := matchingRepo(dir, project)
	if err != nil {
		return nil, err
	}
	if repo == nil {
		return nil, fmt.Errorf("no matching remote for %s on %s", project, config.ServerUrl)
	}
	return repo.sync(cmd, selected, scope, sources, checkout, nil)
}

// Closed PRs can outlive their branches. A fork's source may also be
// inaccessible, so fetch the recorded head from the target for review.
type recordedHead struct {
	prDetail
	fetchProject string
}

func (h recordedHead) fetch(repo *stackRepo) error {
	_, err := repo.networkGit("fetch", "--no-recurse-submodules", "--no-tags", "--no-prune", "--no-write-fetch-head", "--",
		config.ServerUrl+"/"+h.fetchProject, h.HeadCommitHash)
	return err
}

func (pr prDetail) checkoutHead(cmd *cobra.Command, current string, forWrite bool) (*syncResult, error) {
	if current != pr.SourceProject && current != pr.TargetProject {
		return nil, fmt.Errorf("pull request %s has source project %s and target project %s, but current project is %s", pr.Reference, pr.SourceProject, pr.TargetProject, current)
	}
	repo, err := matchingRepo(workingDirOf(cmd), current)
	if err != nil {
		return nil, err
	}
	if repo == nil {
		return nil, errNoCurrentProject
	}
	head := recordedHead{pr, pr.TargetProject}
	if forWrite {
		head.fetchProject = pr.SourceProject
	}
	if forWrite || strings.HasPrefix(pr.Status, "OPEN") && current == pr.SourceProject {
		if err := repo.verifyBranch(pr.SourceBranch, pr.HeadCommitHash); err != nil {
			return nil, err
		}
		return repo.sync(cmd, pr.Reference, single, []rebaseStep{pr.source(pr.Reference)}, true, &head)
	}
	if err := head.fetch(repo); err != nil {
		return nil, err
	}
	if err := repo.safeCheckout(pr.HeadCommitHash); err != nil {
		return nil, err
	}
	if _, err := repo.git("switch", "--detach", "--no-recurse-submodules", "--no-overwrite-ignore", pr.HeadCommitHash); err != nil {
		return nil, err
	}
	result := &syncResult{Project: pr.TargetProject, Selected: pr.Reference, Scope: single, Branches: []branchResult{}}
	err = updateRetrievedSubmodules(repo.dir, quietGit)
	final, e := repo.branch()
	result.Checkout = optional(final)
	err = errors.Join(err, e)
	if err != nil {
		result.Error = err.Error()
	}
	return result, err
}

func (r *stackRepo) autoSync(cmd *cobra.Command, selected string, scope stackScope) (*syncResult, error) {
	var sources []rebaseStep
	var err error
	// Ordinary PRs need no trunk or stack subscription. The last update's
	// recorded target can lag behind the live target by any number of commits.
	if scope == single {
		var pr prDetail
		pr, err = getPullRequestDetail(selected, false)
		if err == nil && (!pr.openIn(r.project) || pr.Stack != nil && len(pr.Stack.Errors) > 0) {
			err = fmt.Errorf("%s is no longer an eligible open PR in %s", selected, r.project)
		}
		sources = []rebaseStep{pr.source(selected)}
	} else {
		var s stackSnapshot
		s, _, err = getStack(selected)
		if err == nil && (s.Selected != selected || s.Project != r.project) {
			err = fmt.Errorf("stack selection changed. Refresh and retry")
		}
		if err == nil {
			sources, err = s.sources(scope)
		}
	}
	if err != nil {
		branch, _ := r.branch()
		return &syncResult{Project: r.project, Selected: selected, Scope: scope, Checkout: optional(branch), Branches: []branchResult{}, Error: err.Error()}, err
	}
	return r.sync(cmd, selected, scope, sources, false, nil)
}

type branchUpdate struct {
	step         rebaseStep
	before       localBranch
	selectBranch bool
	result       *branchResult
	recorded     *recordedHead
	rebaseBase   string
}

func (u branchUpdate) changesCheckout(current string) bool {
	return u.selectBranch && u.step.Source != current || u.step.Source == current && u.moves()
}

func (u branchUpdate) moves() bool {
	switch u.result.Action {
	case "created", "fast-forwarded", "refreshed", "rebased":
		return true
	}
	return false
}

func (r *stackRepo) decide(u *branchUpdate, checkout, rebaseLocal bool) (string, error) {
	local, s := u.before, u.step
	if local.tip == "" {
		if checkout {
			return "created", nil
		}
		return "skipped", errors.New("branch is absent locally")
	}
	if !local.tracks(r.remote, s.Source) {
		if local.remote != "" || local.merge != "" {
			return "blocked", fmt.Errorf("upstream does not match %s/%s", r.remote, s.Source)
		}
		if local.tip != s.SourceTip {
			return "blocked", errors.New("no upstream and tips differ")
		}
		if checkout {
			return "tracked", nil
		}
	}
	if local.tip == s.SourceTip {
		return "unchanged", nil
	}
	if behind, err := r.ancestor(local.tip, s.SourceTip); err != nil {
		return "blocked", err
	} else if behind {
		return "fast-forwarded", nil
	}
	if ahead, err := r.ancestor(s.SourceTip, local.tip); err != nil {
		return "blocked", err
	} else if ahead {
		return "ahead", nil
	}
	if u.recorded != nil {
		if strings.HasPrefix(u.recorded.Status, "OPEN") && u.recorded.hasPublishedHead(local.tip) {
			return "refreshed", nil
		}
	} else {
		pr, err := r.verifiedPR(s)
		if err != nil {
			return "", err
		}
		if pr.hasPublishedHead(local.tip) {
			return "refreshed", nil
		}
		if rebaseLocal {
			u.rebaseBase, err = r.localRebaseBase(pr, local.tip)
			if err != nil {
				return "blocked", err
			}
			return "rebased", nil
		}
	}
	return "blocked", fmt.Errorf("divergent tip was not a published head of %s", s.Reference)
}

func (r *stackRepo) checkUpdate(u branchUpdate, current string, owners map[string]string) error {
	name := u.step.Source
	if owner := owners[name]; owner != "" && owner != r.dir && (u.moves() || u.selectBranch) {
		return fmt.Errorf("checked out in another worktree at %s", owner)
	}
	if u.changesCheckout(current) {
		tip := u.before.tip
		if u.moves() {
			tip = u.step.SourceTip
		}
		if err := r.safeCheckout(tip); err != nil {
			return err
		}
		if u.rebaseBase != "" {
			// A path added and deleted during replay is absent from the tip diff.
			return r.checkIgnoredChanges("log", "--format=", "--no-renames", "--name-only", "-z", u.rebaseBase+".."+u.before.tip, "--")
		}
	}
	return nil
}

func (r *stackRepo) apply(u branchUpdate, start string) error {
	name := u.step.Source
	current, err := r.branch()
	if err != nil {
		return err
	}
	if current != start {
		return fmt.Errorf("checkout changed during sync")
	}
	before, err := r.inspect(name)
	if err != nil {
		return err
	}
	if before != u.before {
		return fmt.Errorf("local branch or upstream changed during sync")
	}
	owners, err := r.worktrees()
	if err != nil {
		return err
	}
	if err = r.checkUpdate(u, current, owners); err != nil {
		return err
	}
	if u.recorded != nil {
		// Fetching a commit by ID does not populate the remote-tracking ref.
		if _, err := r.git("update-ref", "refs/remotes/"+r.remote+"/"+name, u.step.SourceTip); err != nil {
			return err
		}
	}
	if u.rebaseBase != "" {
		if err := r.rebaseLocal(u, name == current); err != nil {
			return err
		}
		tip, err := r.tip(name)
		if err != nil {
			return err
		}
		u.result.NewHead = optional(tip)
	} else if u.moves() {
		if err := r.move(name, before.tip, u.step.SourceTip, name == current); err != nil {
			return err
		}
		u.result.NewHead = optional(u.step.SourceTip)
	}
	if u.result.Action == "created" || u.result.Action == "tracked" {
		if err := r.track(name); err != nil {
			return err
		}
	}
	if u.selectBranch && name != current {
		if err := r.switchTo(name); err != nil {
			return err
		}
	}
	if u.recorded != nil && r.project != u.recorded.SourceProject {
		if err := switchRemoteProject(r.dir, r.remote, u.recorded.SourceProject, quietGit); err != nil {
			return err
		}
	}
	if u.changesCheckout(current) {
		return updateRetrievedSubmodules(r.dir, quietGit)
	}
	return nil
}

func (r *stackRepo) sync(cmd *cobra.Command, selected string, scope stackScope, sources []rebaseStep, checkout bool, recorded *recordedHead) (result *syncResult, err error) {
	result = &syncResult{Project: r.project, Selected: selected, Scope: scope, Branches: make([]branchResult, len(sources))}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	start, err := r.branch()
	if err != nil {
		return result, err
	}
	defer func() {
		final, e := r.branch()
		err = errors.Join(err, e)
		result.Checkout = optional(final)
		if err != nil {
			result.Error = err.Error()
		}
	}()
	heads := map[string]string{}
	updates := make([]branchUpdate, len(sources))
	for i, s := range sources {
		b := &result.Branches[i]
		local, e := r.inspect(s.Source)
		if e != nil {
			return result, e
		}
		*b = branchResult{s.Source, optional(local.tip), optional(local.tip), "skipped", "shared verification did not complete"}
		updates[i] = branchUpdate{step: s, before: local, selectBranch: checkout && s.Reference == selected, result: b, recorded: recorded}
		heads[s.Source] = s.SourceTip
		heads[s.Target] = s.TargetTip
	}
	if recorded != nil {
		result.Project = recorded.TargetProject
		err = recorded.fetch(r)
	} else {
		err = r.fetch(heads, true)
	}
	if err != nil {
		return result, err
	}
	owners, err := r.worktrees()
	if err != nil {
		return result, err
	}

	// Preflight every source before the first local move. Switch last so
	// unrelated failures cannot strand us on an intermediate branch.
	rebaseLocal, _ := cmd.Flags().GetBool("rebase-local")
	for i := range updates {
		u := &updates[i]
		b := u.result
		b.Reason = ""
		action, problem := r.decide(u, checkout, rebaseLocal)
		if action == "" {
			for j := range result.Branches {
				result.Branches[j].Action = "skipped"
				result.Branches[j].Reason = "could not verify the snapshot: " + problem.Error()
			}
			return result, problem
		}
		b.Action = action
		if problem == nil {
			if problem = r.checkUpdate(*u, start, owners); problem != nil {
				b.Action = "blocked"
			}
		}
		if problem != nil {
			b.Reason = problem.Error()
		}
		if b.Action == "ahead" {
			cmd.PrintErrf("Local %s is ahead of %s/%s. Preserving local commits.\n", b.Branch, r.remote, b.Branch)
		}
	}
	var incomplete bool
	for _, last := range []bool{false, true} {
		for _, u := range updates {
			// A conflict detaches HEAD until the user continues or aborts.
			if (u.selectBranch || u.rebaseBase != "" && u.step.Source == start) != last {
				continue
			}
			b := u.result
			if b.Action != "blocked" && (u.recorded != nil || u.moves() || b.Action == "tracked" || u.changesCheckout(start)) {
				if ctx.Err() != nil {
					b.Action, b.Reason = "skipped", "interrupted before updating branch"
					incomplete = true
					continue
				}
				if e := r.apply(u, start); e != nil {
					b.Action, b.Reason = "failed", e.Error()
					if tip, e := r.tip(b.Branch); e == nil {
						b.NewHead = optional(tip)
					}
				}
			}
			if b.Action == "blocked" || b.Action == "failed" {
				if wantsJSON(cmd) {
					cmd.PrintErrf("%s %s: %s\n", b.Branch, b.Action, b.Reason)
				}
				incomplete = true
			}
		}
	}
	if incomplete {
		return result, fmt.Errorf("local branch updates incomplete. Successful updates were kept")
	}
	return result, nil
}
