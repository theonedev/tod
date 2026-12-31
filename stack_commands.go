package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

type stackScope string

const (
	single      stackScope = "SINGLE"
	subtree     stackScope = "SUBTREE"
	parents     stackScope = "PARENTS"
	entireStack stackScope = "ENTIRE_STACK"
)

func (s stackScope) flag() string {
	switch s {
	case subtree:
		return "--subtree"
	case parents:
		return "--parents"
	case entireStack:
		return "--all"
	}
	return ""
}

func addScopeFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("subtree", false, "Include descendants of the selected PR")
	cmd.Flags().Bool("parents", false, "Include ancestors on the selected PR's merge path")
	cmd.Flags().Bool("all", false, "Include all PRs in this stack")
	cmd.MarkFlagsMutuallyExclusive("subtree", "parents", "all")
}

func requestedScope(cmd *cobra.Command) stackScope {
	for _, scope := range []stackScope{subtree, parents, entireStack} {
		if set, _ := cmd.Flags().GetBool(scope.flag()[2:]); set {
			return scope
		}
	}
	return single
}

// Return the selected reference and the local project separately. Checkout
// of a fork may need a different remote than the PR's target project.
func selectedPR(cmd *cobra.Command, args []string) (ref, project string, err error) {
	_, project, err = findProjectRemote(workingDirOf(cmd), true, "")
	if err != nil && !errors.Is(err, errNoCurrentProject) {
		return "", "", err
	}
	if len(args) > 0 {
		ref = args[0]
	} else {
		if project == "" {
			return "", "", fmt.Errorf("no matching project remote on %s. Supply a qualified PR", config.ServerUrl)
		}
		branch, err := currentBranch(workingDirOf(cmd))
		if err != nil {
			return "", "", err
		}
		if branch == "" {
			return "", "", fmt.Errorf("detached HEAD. Supply a PR reference")
		}
		ref, err = openPullRequestNumber(project, branch, true)
		if err != nil {
			return "", "", fmt.Errorf("%w. Supply a PR reference", err)
		}
	}
	ref, err = qualifyReference(ref, project)
	return ref, project, err
}

type stackError struct {
	Message    string   `json:"message"`
	References []string `json:"references"`
	Branches   []struct {
		Source string `json:"source"`
		Target string `json:"target"`
	} `json:"branches"`
}

func graphErrors(problems []stackError) string {
	var out strings.Builder
	for _, p := range problems {
		fmt.Fprintf(&out, "\n%s", p.Message)
		rows := stackTable(&out)
		for i, b := range p.Branches {
			fmt.Fprintf(rows, "\n  %s\t %s\t → %s", p.References[i], b.Source, b.Target)
		}
		rows.Flush()
	}
	return out.String()
}

type stackSummary struct {
	Trunk, BlockingAncestor string
	MergePath, Remaining    []string
	Errors                  []stackError
}

type stackMember struct {
	Reference, Title, SourceBranch, TargetBranch, HeadCommitHash string
	SourceOutdated                                               bool
}

type stackSnapshot struct {
	stackSummary
	Project, Selected, State, TrunkHead string
	Members                             []stackMember
}

type rebaseStep struct {
	Reference string `json:"reference"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	SourceTip string `json:"sourceTip"`
	TargetTip string `json:"targetTip"`
}

type rebasePlan struct {
	Scope stackScope   `json:"scope"`
	Steps []rebaseStep `json:"steps"`
}

type planResponse struct {
	Project, Selected, State, RebasePlanToken string
	Errors                                    []stackError
	RebasePlan                                rebasePlan
}

func rebaseQuery(ref string, scope stackScope) url.Values {
	return url.Values{"reference": {ref}, "scope": {string(scope)}}
}

func getPlan(ref string, scope stackScope) (planResponse, error) {
	body, err := apiGetBytes("get-pull-request-rebase-plan", rebaseQuery(ref, scope))
	var result planResponse
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal(body, &result); err != nil {
		return result, err
	}
	if result.State != "INVALID" && result.RebasePlan.Scope != scope {
		return result, fmt.Errorf("expected a %s rebase plan, got %q", scope, result.RebasePlan.Scope)
	}
	return result, nil
}

func getStack(ref string) (stackSnapshot, []byte, error) {
	body, err := getEntityData("get-pull-request-stack", ref)
	var stack stackSnapshot
	if err != nil {
		if strings.Contains(err.Error(), "Select an open pull request") {
			err = fmt.Errorf("%w. Select a surviving open PR", err)
		}
		return stack, nil, err
	}
	err = json.Unmarshal(body, &stack)
	return stack, body, err
}

// OneDev returns a project key when available, even for a path or number lookup.
func (s stackSnapshot) matchesSelection(ref string) bool {
	project, number, byPath := strings.Cut(ref, "#")
	if !byPath {
		key, number, ok := strings.Cut(ref, "-")
		return ok && s.Selected == key+"-"+strings.TrimLeft(number, "0")
	}
	if path, _, ok := strings.Cut(s.Selected, "#"); ok && path != s.Project {
		return false
	}
	return strings.EqualFold(project, s.Project) && shortPR(s.Selected) == "#"+strings.TrimLeft(number, "0")
}

func (s stackSnapshot) matchesDetail(pr prDetail, sources []rebaseStep) bool {
	if !pr.openIn(s.Project) || pr.Reference != s.Selected || !slices.Contains(sources, pr.source(pr.Reference)) {
		return false
	}
	// A single PR's detail omits the stack summary.
	if pr.Stack == nil {
		return s.State == "SINGLE"
	}
	return s.State == "STACKED" && len(pr.Stack.Errors) == 0 && pr.Stack.Trunk == s.Trunk &&
		slices.Equal(pr.Stack.MergePath, s.MergePath) && slices.Equal(pr.Stack.Remaining, s.Remaining)
}

// Members are parent first. Only sources enter the local plan. Targets
// outside the scope still provide the tips against which to verify fetches.
func (s stackSnapshot) sources(scope stackScope) ([]rebaseStep, error) {
	if s.State == "INVALID" {
		return nil, fmt.Errorf("invalid stack%s", graphErrors(s.Errors))
	}
	heads := map[string]string{s.Trunk: s.TrunkHead}
	path := make(map[string]bool)
	for _, ref := range s.MergePath {
		path[ref] = true
	}
	pathTarget := s.Trunk
	pathIndex := 0
	included := make(map[string]bool)
	found := false
	var result []rebaseStep
	for _, m := range s.Members {
		target, ok := heads[m.TargetBranch]
		if !ok || heads[m.SourceBranch] != "" || target == "" || m.HeadCommitHash == "" {
			return nil, fmt.Errorf("inconsistent stack at %s (%s → %s). Refresh the stack", m.Reference, m.SourceBranch, m.TargetBranch)
		}
		if path[m.Reference] {
			if pathIndex >= len(s.MergePath) || s.MergePath[pathIndex] != m.Reference || m.TargetBranch != pathTarget {
				return nil, fmt.Errorf("inconsistent merge path at %s. Refresh the stack", m.Reference)
			}
			pathIndex++
			pathTarget = m.SourceBranch
		}
		heads[m.SourceBranch] = m.HeadCommitHash
		selected := m.Reference == s.Selected
		if selected {
			found = true
		}
		if selected || scope == entireStack || scope == parents && path[m.Reference] || scope == subtree && included[m.TargetBranch] {
			included[m.SourceBranch] = true
			result = append(result, rebaseStep{m.Reference, m.SourceBranch, m.TargetBranch, m.HeadCommitHash, target})
		}
	}
	if !found || pathIndex == 0 || pathIndex != len(s.MergePath) || s.MergePath[pathIndex-1] != s.Selected {
		return nil, fmt.Errorf("inconsistent merge path for %s. Refresh the stack", s.Selected)
	}
	return result, nil
}

func (s stackSnapshot) matches(plan planResponse) bool {
	if s.Project != plan.Project || s.Selected != plan.Selected || plan.State == "INVALID" {
		return false
	}
	members, err := s.sources(entireStack)
	if err != nil {
		return false
	}
	byRef := make(map[string]rebaseStep)
	for _, m := range members {
		byRef[m.Reference] = m
	}
	for _, step := range plan.RebasePlan.Steps {
		if m, ok := byRef[step.Reference]; !ok || m != step {
			return false
		}
	}
	return true
}

var prStackCmd = &cobra.Command{
	Use:   "stack [pr]",
	Short: "Show the published tree, outdated branches, merge path and whole-stack rebase steps",
	Long: `Show the published tree of open same-project PRs rooted at a configured trunk.
Omit the PR to use the current source branch. Outside a checkout, supply a
qualified PR. The tree marks the selected PR with * and shows pending rebase
steps for the entire stack.`,
	Example: `  tod pr stack
  tod pr stack team/app#102 --json`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ref, _, err := selectedPR(cmd, args)
		if err != nil {
			return err
		}
		stack, body, err := getStack(ref)
		if err != nil {
			return err
		}
		var plan *rebasePlan
		if stack.State != "INVALID" {
			var response planResponse
			response, err = getPlan(ref, entireStack)
			if err == nil {
				if stack.matches(response) {
					plan = &response.RebasePlan
				} else {
					err = fmt.Errorf("the stack changed during inspection. Refresh with tod pr stack %s", stack.Selected)
				}
			}
		}
		if wantsJSON(cmd) {
			var result map[string]json.RawMessage
			if e := json.Unmarshal(body, &result); e != nil {
				return e
			}
			if plan != nil {
				result["rebasePlan"], _ = json.Marshal(plan)
			}
			return writeJSONResult(cmd, result, err)
		}
		stack.print(cmd, plan)
		return err
	},
}

func shortPR(ref string) string {
	if i := strings.LastIndexAny(ref, "#-"); i >= 0 {
		return "#" + ref[i+1:]
	}
	return ref
}

func shortPRs(refs []string, separator string) string {
	if len(refs) == 0 {
		return "none"
	}
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = shortPR(ref)
	}
	return strings.Join(names, separator)
}

func (s stackSnapshot) print(cmd *cobra.Command, plan *rebasePlan) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s  %s", s.Project, s.Trunk)
	if s.State == "INVALID" {
		fmt.Fprintf(out, "  INVALID (%s)%s\n", s.Selected, graphErrors(s.Errors))
		return
	}
	if s.State == "SINGLE" {
		fmt.Fprint(out, "  (single PR)")
	}
	fmt.Fprintln(out)
	last := make(map[string]string)
	for _, m := range s.Members {
		last[m.TargetBranch] = m.SourceBranch
	}
	prefix := make(map[string]string)
	for _, m := range s.Members {
		edge, indent := "├── ", "│   "
		if last[m.TargetBranch] == m.SourceBranch {
			edge, indent = "└── ", "    "
		}
		prefix[m.SourceBranch] = prefix[m.TargetBranch] + indent
		fmt.Fprintf(out, "%s%s%s %s  %s", prefix[m.TargetBranch], edge, shortPR(m.Reference), m.SourceBranch, m.Title)
		if m.SourceOutdated {
			fmt.Fprint(out, " [outdated]")
		}
		if m.Reference == s.Selected {
			fmt.Fprint(out, " *")
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintln(out)
	summary := stackTable(out)
	fmt.Fprintf(summary, "Merge order for %s\t  %s\n", shortPR(s.Selected), shortPRs(s.MergePath, " → "))
	fmt.Fprintf(summary, "Remaining PRs\t  %s\n", shortPRs(s.Remaining, ", "))
	if plan != nil {
		var pending []string
		for _, step := range plan.Steps {
			pending = append(pending, step.Reference)
		}
		fmt.Fprintf(summary, "Pending rebase steps (whole stack)\t  %s\n", shortPRs(pending, " → "))
	}
	summary.Flush()
}
