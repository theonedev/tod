package main

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

// Suggestions are best effort. Nothing read here replaces the reviewed token
// or turns a successful landing into a failed command.
func mergePullRequest(cmd *cobra.Command, ref, token, message string) error {
	current, err := currentProjectFor(cmd)
	if err != nil {
		return err
	}
	ref, err = qualifyReference(ref, current)
	if err != nil {
		return err
	}
	var before prDetail
	if current != "" {
		before, _ = getPullRequestDetail(ref, false)
	}
	body, err := postText("merge-pull-request", url.Values{
		"reference": {ref}, "mergePlanToken": {token},
	}, message)
	if err != nil {
		if before.Status == "" {
			before, _ = getPullRequestDetail(ref, false)
		}
		mergeConflictAdvice(cmd, ref, before, err)
		return err
	}
	if err := emit(cmd, body); err != nil {
		return err
	}
	var response struct {
		RebaseErrors []struct{ Reference, Source, Target, Reason, Message string }
	}
	if json.Unmarshal(body, &response) == nil {
		for _, failure := range response.RebaseErrors {
			cmd.PrintErrf("Merge succeeded, but %s (%s → %s) failed to rebase: %s\n", failure.Reference, failure.Source, failure.Target, failure.Message)
			if failure.Reason == "CONFLICT" {
				cmd.PrintErrf("To resolve the conflict, run tod pr rebase %s\n", failure.Reference)
			}
		}
	}
	if before.TargetProject != "" && before.openIn(before.TargetProject) {
		if repo, e := matchingRepo(workingDirOf(cmd), before.TargetProject); e == nil && repo != nil {
			repo.mergeSuggestions(cmd, ref, current, before.Stack)
		}
	}
	return nil
}

func mergeConflictAdvice(cmd *cobra.Command, ref string, pr prDetail, failure error) {
	if !pr.openIn(pr.TargetProject) || pr.Stack != nil && len(pr.Stack.Errors) != 0 {
		return
	}
	blocker, affected := ref, pr
	var ancestors []string
	if pr.Stack != nil {
		for _, parent := range pr.Stack.MergePath[:max(0, len(pr.Stack.MergePath)-1)] {
			if ancestor, e := getPullRequestDetail(parent, false); e == nil {
				ancestors = append(ancestors, ancestor.SourceBranch)
				if parent == pr.Stack.BlockingAncestor {
					blocker, affected = parent, ancestor
				}
			}
		}
	}
	conflict := strings.Contains(strings.ToLower(failure.Error()), "conflict")
	if !affected.HasMergeConflicts && !conflict {
		return
	}
	cmd.PrintErrf("Merge conflict on %s (%s → %s).\n", blocker, affected.SourceBranch, affected.TargetBranch)
	if pr.Stack == nil {
		cmd.PrintErrf("To resolve it, run tod pr rebase %s\n", ref)
	} else {
		if len(ancestors) > 0 {
			cmd.PrintErrf("This can rewrite ancestor branches including %s.\n", strings.Join(ancestors, ", "))
		}
		cmd.PrintErrf("Preview with tod pr rebase %s --parents --dry-run\nTo update the merge path, run tod pr rebase %s --parents\n", ref, ref)
	}
	cmd.PrintErrln("Review the updated changes and checks and obtain a fresh mergePlanToken before merging.")
}

func (r *stackRepo) mergeSuggestions(cmd *cobra.Command, ref, current string, stack *stackSummary) {
	merged := []string{ref}
	if stack != nil {
		merged = stack.MergePath
		for _, candidate := range stack.Remaining {
			pr, err := getPullRequestDetail(candidate, false)
			if err != nil || !pr.openIn(r.project) {
				continue
			}
			if tip, err := r.tip(pr.SourceBranch); err == nil && tip != "" {
				arg := candidate
				if current == r.project {
					arg = strings.TrimPrefix(shortPR(candidate), "#")
				}
				cmd.PrintErrf("To refresh local %s from its published tip only, run tod pr sync %s\n", pr.SourceBranch, arg)
			}
		}
	}
	owners, err := r.worktrees()
	if err != nil {
		return
	}
	suggested := make(map[string]bool)
	for _, candidate := range merged {
		pr, err := getPullRequestDetail(candidate, false)
		if err != nil || pr.Status != "MERGED" || pr.SourceProject != r.project || pr.TargetProject != r.project {
			continue
		}
		name := pr.SourceBranch
		if suggested[name] || owners[name] != "" || r.verifyBranch(name, pr.HeadCommitHash) != nil {
			continue
		}
		local, err := r.inspect(name)
		if err != nil || !local.tracks(r.remote, name) {
			continue
		}
		if known, e := r.ancestor(local.tip, pr.HeadCommitHash); e != nil || !known {
			continue
		}
		if _, err := r.networkGit("ls-remote", "--exit-code", "--refs", "--", r.remote, "refs/heads/"+name); gitExited(err, 2) {
			cmd.PrintErrf("Optional local cleanup: git branch -d -- %s\n", shellArg(name))
			suggested[name] = true
		}
	}
}
