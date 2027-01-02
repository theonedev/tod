package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var prRebaseCmd = &cobra.Command{
	Use:   "rebase [pr]",
	Short: "Rebase published PR sources onto their immediate targets on OneDev",
	Long: `OneDev rebases published commits and can publish immediately. The default
scope is just the selected open same-project PR. Omit the PR to use the
current source branch. Use --parents, --subtree or --all to include related
PRs in a stack. Preview any scope with --dry-run.

In a matching checkout, tod checks every scheduled source for unpublished
commits first. Push intended commits yourself or use --ignore-local-changes
to rebase published sources only. This never pushes local changes or
overrides checkout and sync safety.

On success, tod refreshes existing local sources in scope. On conflict,
edit the listed files in this worktree. Run tod pr rebase --continue to
submit and resume the saved scope or tod pr rebase --abort to cancel
offline. Continuing can publish immediately. Completed updates are kept.
Use --json for structured results, including partial results on failure.`,
	Example: `  tod pr rebase 102
  tod pr rebase 102 --parents --dry-run
  tod pr rebase --subtree
  tod pr rebase --continue
  tod pr rebase --abort`,
	Args: func(cmd *cobra.Command, args []string) error {
		abort, _ := cmd.Flags().GetBool("abort")
		resume, _ := cmd.Flags().GetBool("continue")
		if abort || resume {
			if len(args) > 0 {
				return fmt.Errorf("--continue and --abort do not take a PR")
			}
			return nil
		}
		return cobra.MaximumNArgs(1)(cmd, args)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		abort, _ := cmd.Flags().GetBool("abort")
		resume, _ := cmd.Flags().GetBool("continue")
		f := &rebaseFlow{cmd: cmd}
		f.result.Steps = []stepOutcome{}
		var err error
		if abort || resume {
			err = f.resume(abort)
		} else {
			ref, _, e := selectedPR(cmd, args)
			if e != nil {
				return e
			}
			f.op.Scope = requestedScope(cmd)
			f.op.Ignore, _ = cmd.Flags().GetBool("ignore-local-changes")
			f.op.Server = config.ServerUrl
			dry, _ := cmd.Flags().GetBool("dry-run")
			err = f.execute(ref, dry)
		}
		if f.op.Selected != "" {
			f.result.Project, f.result.Selected, f.result.Scope = f.op.Project, f.op.Selected, f.op.Scope
			if wantsJSON(cmd) {
				return writeJSONResult(cmd, f.result, err)
			}
			f.result.print(cmd.OutOrStdout(), err)
		}
		return err
	},
}

func initRebaseFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("json", false, "Print the rebase result or preview as JSON")
	cmd.Flags().Bool("ignore-local-changes", false, "Warn about unpublished commits and rebase published sources only")
	cmd.Flags().Bool("continue", false, "Submit edits and resume the saved rebase in this worktree")
	cmd.Flags().Bool("abort", false, "Discard resolution edits and restore the original checkout offline")
	cmd.MarkFlagsMutuallyExclusive("continue", "abort")
	addScopeFlags(cmd)
	cmd.Flags().Bool("dry-run", false, "Show the fresh plan and local blockers without publishing or syncing")
	cmd.MarkFlagsMutuallyExclusive("dry-run", "ignore-local-changes")
	for _, name := range []string{"ignore-local-changes", "dry-run", "subtree", "parents", "all"} {
		cmd.MarkFlagsMutuallyExclusive(name, "continue")
		cmd.MarkFlagsMutuallyExclusive(name, "abort")
	}
}

type rebaseOperation struct {
	Server   string     `json:"server"`
	Project  string     `json:"project"`
	Selected string     `json:"selected"`
	Scope    stackScope `json:"scope"`
	Ignore   bool       `json:"ignoreLocalChanges"`
}

func (op rebaseOperation) retry() string {
	command := "tod pr rebase " + op.Selected
	if op.Scope != single {
		command += " " + op.Scope.flag()
	}
	if op.Ignore {
		command += " --ignore-local-changes"
	}
	return command
}

type commitBlocker struct {
	Reference string `json:"reference"`
	Branch    string `json:"branch"`
	LocalHead string `json:"localHead"`
	SourceTip string `json:"sourceTip"`
	Reason    string `json:"reason"`
}

type preflight struct {
	Status   string          `json:"status"`
	Blockers []commitBlocker `json:"blockers"`
	Reason   string          `json:"reason,omitempty"`
}

type diagnostics struct {
	Reason        string   `json:"reason,omitempty"`
	Message       string   `json:"message,omitempty"`
	FileCount     *int     `json:"fileCount,omitempty"`
	Paths         []string `json:"paths,omitempty"`
	OriginalMerge string   `json:"originalMerge,omitempty"`
}

type stepOutcome struct {
	Reference      string  `json:"reference"`
	Source         string  `json:"source"`
	Target         string  `json:"target"`
	OldHead        string  `json:"oldHead"`
	NewHead        *string `json:"newHead"`
	Status         string  `json:"status"`
	BlockingParent string  `json:"blockingParent,omitempty"`
	diagnostics
}

type rebaseResult struct {
	Project           string             `json:"project"`
	Selected          string             `json:"selected"`
	Scope             stackScope         `json:"scope"`
	State             string             `json:"state,omitempty"`
	Errors            []stackError       `json:"errors,omitempty"`
	Preflight         *preflight         `json:"preflight,omitempty"`
	Steps             any                `json:"steps"`
	PendingResolution *resolutionSummary `json:"pendingResolution,omitempty"`
	Completed         *resolutionSummary `json:"completedResolution,omitempty"`
	Sync              *syncResult        `json:"sync,omitempty"`
}

type rebaseFlow struct {
	cmd    *cobra.Command
	repo   *stackRepo
	op     rebaseOperation
	result rebaseResult
}

// Collect all local blockers against the same checked plan. Reading missing
// objects and checking published heads may take time, so take another look
// at every local source (including missing branches) before submission.
func (r *stackRepo) checkSources(steps []rebaseStep) ([]commitBlocker, error) {
	for {
		blockers := []commitBlocker{}
		observed := map[string]string{}
		for _, s := range steps {
			if err := r.verifyBranch(s.Source, s.SourceTip); err != nil {
				return nil, err
			}
			tip, err := r.tip(s.Source)
			if err != nil {
				return nil, err
			}
			observed[s.Source] = tip
			if tip == "" || tip == s.SourceTip {
				continue
			}
			if _, err := r.git("cat-file", "-e", s.SourceTip+"^{commit}"); err != nil {
				if err := r.fetch(map[string]string{s.Source: s.SourceTip}, false); err != nil {
					return nil, err
				}
			}
			if behind, _ := r.ancestor(tip, s.SourceTip); behind {
				continue
			}
			pr, err := r.verifiedPR(s)
			if err != nil {
				return nil, err
			}
			if pr.hasPublishedHead(tip) {
				continue
			}
			reason := "unverified_divergence"
			if ahead, _ := r.ancestor(s.SourceTip, tip); ahead {
				reason = "ahead"
			}
			blockers = append(blockers, commitBlocker{s.Reference, s.Source, tip, s.SourceTip, reason})
		}
		stable := true
		for name, old := range observed {
			tip, err := r.tip(name)
			if err != nil {
				return nil, err
			}
			if tip != old {
				stable = false
				break
			}
		}
		if stable {
			return blockers, nil
		}
	}
}

func (f *rebaseFlow) preflight(steps []rebaseStep, dry bool) error {
	p := &preflight{Status: "passed", Blockers: []commitBlocker{}}
	if f.repo == nil {
		p.Status = "skipped"
		p.Reason = "no matching checkout for " + f.op.Project + " on " + f.op.Server
		f.result.Preflight = p
		return nil
	}
	blockers, err := f.repo.checkSources(steps)
	if err != nil {
		return err
	}
	f.result.Preflight = p
	if len(blockers) == 0 {
		return nil
	}
	p.Blockers = blockers
	p.Status = "blocked"
	if f.op.Ignore {
		p.Status = "ignored"
	}
	for _, b := range blockers {
		if f.op.Ignore {
			f.cmd.PrintErr("Warning: ignoring local commits. ")
		}
		if b.Reason == "ahead" {
			f.cmd.PrintErrf("Local %s is ahead of the published source for %s. Push first if these commits belong to the PR.\n", b.Branch, b.Reference)
		} else {
			f.cmd.PrintErrf("Cannot verify the local history of %s for %s. Inspect and reconcile the histories first.\n", b.Branch, b.Reference)
		}
	}
	if dry || f.op.Ignore {
		return nil
	}
	return fmt.Errorf("to rebase only the published sources, run %s --ignore-local-changes", f.op.retry())
}

func (f *rebaseFlow) execute(ref string, dry bool) error {
	plan, err := getPlan(ref, f.op.Scope)
	if err != nil {
		return err
	}
	if f.op.Selected != "" && (plan.Selected != f.op.Selected || plan.Project != f.op.Project) {
		return fmt.Errorf("original PR selection changed")
	}
	f.op.Project, f.op.Selected = plan.Project, plan.Selected
	if plan.State == "INVALID" {
		f.result.State, f.result.Errors = plan.State, plan.Errors
		return fmt.Errorf("invalid stack%s", graphErrors(plan.Errors))
	}
	if plan.RebasePlanToken == "" {
		return fmt.Errorf("OneDev returned no rebase plan token")
	}
	if f.repo == nil {
		f.repo, err = matchingRepo(workingDirOf(f.cmd), plan.Project)
		if err != nil {
			return err
		}
	}
	if f.repo != nil && !dry {
		path, err := f.repo.gitPath("tod-resolution.json")
		if err != nil {
			return err
		}
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("a rebase is already paused in this worktree. Continue or abort the saved operation first")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	steps := plan.RebasePlan.Steps
	if err = f.preflight(steps, dry); err != nil {
		return err
	}
	if dry {
		f.result.Steps = steps
		return nil
	}

	data, err := postJSON("rebase-pull-request", rebaseQuery(ref, f.op.Scope), map[string]string{"rebasePlanToken": plan.RebasePlanToken})
	if err != nil {
		return fmt.Errorf("%w. Inspect the PR before retrying with a fresh plan", err)
	}
	var response struct {
		Project, Selected string
		Scope             stackScope
		Steps             []stepOutcome
		PendingResolution *sourceResolution
	}
	if err = json.Unmarshal(data, &response); err != nil {
		return err
	}
	f.result.Steps = response.Steps
	if response.Project != plan.Project || response.Selected != plan.Selected || response.Scope != f.op.Scope || len(steps) != len(response.Steps) {
		return fmt.Errorf("execution does not match the checked plan. Inspect the published branches")
	}
	var failed bool
	for i, s := range response.Steps {
		if s.Reference != steps[i].Reference || s.OldHead != steps[i].SourceTip {
			return fmt.Errorf("unexpected step for %s. Inspect the published branches", s.Reference)
		}
		if s.Status != "updated" && s.Status != "unchanged" {
			failed = true
			if s.FileCount != nil {
				f.unsupported(s.Reference, s.Source, s.Target, s.diagnostics)
			} else if wantsJSON(f.cmd) {
				detail := s.Message
				if s.BlockingParent != "" {
					detail = "blocked by " + s.BlockingParent
				}
				f.cmd.PrintErrf("%s (%s → %s) %s: %s %s\n", s.Reference, s.Source, s.Target, s.Status, s.Reason, detail)
			}
		}
	}
	if response.PendingResolution != nil {
		return f.prepare(response.PendingResolution)
	}
	if failed {
		return fmt.Errorf("rebase incomplete. Completed updates were kept")
	}
	return f.sync()
}

func (f *rebaseFlow) sync() error {
	if f.repo == nil {
		return nil
	}
	result, err := f.repo.autoSync(f.cmd, f.op.Selected, f.op.Scope)
	f.result.Sync = result
	if err != nil {
		return fmt.Errorf("server rebase succeeded, but local sync failed: %w", err)
	}
	return nil
}

func (f *rebaseFlow) unsupported(ref, source, target string, d diagnostics) {
	sample := ""
	if d.FileCount != nil && len(d.Paths) < *d.FileCount {
		sample = " (sample)"
	}
	f.cmd.PrintErrf("%s %s: %s\nAffected paths%s: %s\n", ref, d.Reason, d.Message, sample, strings.Join(d.Paths, ", "))
	if d.OriginalMerge != "" {
		f.cmd.PrintErrln("Historical merge", d.OriginalMerge)
	}
	f.cmd.PrintErrf("Rebase %s onto %s manually with Git, push the rebased branch, then retry %s\n", source, target, f.op.retry())
}
