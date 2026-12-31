package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

func selectionLabel(selected string, scope stackScope) string {
	switch scope {
	case parents:
		return selected + " and its ancestors"
	case subtree:
		return selected + " and its descendants"
	case entireStack:
		return selected + " (whole stack)"
	default:
		return selected
	}
}

// Align cells to the widest value. Each format supplies its own spacing
// so phrases like "onto main" keep their natural spacing in a single row.
func stackTable(out io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(out, 0, 0, 0, ' ', 0)
}

func headChange(old, next *string) string {
	if next == nil {
		return ""
	}
	if old == nil || *old == *next {
		return fmt.Sprintf("  %.8s", *next)
	}
	return fmt.Sprintf("  %.8s → %.8s", *old, *next)
}

func printDetails(rows io.Writer, old, next *string, reason string) {
	if next != nil || reason != "" {
		fmt.Fprint(rows, "\t", headChange(old, next))
		if reason != "" {
			fmt.Fprintf(rows, "  (%s)", reason)
		}
	}
	fmt.Fprintln(rows)
}

func (r syncResult) print(out io.Writer, command string) {
	title := "Local sync"
	switch command {
	case "checkout":
		title = "Checkout for " + selectionLabel(r.Selected, r.Scope)
	case "sync":
		title = "Sync for " + selectionLabel(r.Selected, r.Scope)
	}
	if r.Error != "" {
		title += " (incomplete)"
	}
	fmt.Fprintln(out, title)
	rows := stackTable(out)
	for _, b := range r.Branches {
		fmt.Fprintf(rows, "  %s\t  %s", b.Branch, b.Action)
		printDetails(rows, b.OldHead, b.NewHead, b.Reason)
	}
	rows.Flush()
	if r.Checkout == nil {
		fmt.Fprintln(out, "Detached HEAD")
	} else {
		fmt.Fprintln(out, "On branch", *r.Checkout)
	}
}

func (r rebaseResult) print(out io.Writer, runErr error) {
	selection := selectionLabel(r.Selected, r.Scope)
	if c := r.Completed; c != nil {
		fmt.Fprintf(out, "Resolved %s and published %s at %.8s.\n", c.Reference, c.SourceBranch, c.NewHead)
	}
	if r.PendingResolution != nil && r.PendingResolution.Status == "ABORTED" {
		fmt.Fprintf(out, "Aborted rebase for %s. Restored the starting checkout.\n", selection)
		return
	}

	switch steps := r.Steps.(type) {
	case []rebaseStep:
		fmt.Fprintln(out, "Rebase preview for", selection)
		if len(steps) == 0 {
			fmt.Fprintln(out, "  Already up to date.")
		}
		rows := stackTable(out)
		for _, s := range steps {
			fmt.Fprintf(rows, "  %s\t  %s\t (%.8s) onto %s\t (%.8s)\n", s.Reference, s.Source, s.SourceTip, s.Target, s.TargetTip)
		}
		rows.Flush()
	case []stepOutcome:
		// A resolved single PR is already covered by the publication above.
		// Empty steps can also mean a rejected plan or a blocked preflight.
		if r.Completed != nil && r.Scope == single {
			break
		}
		if len(steps) == 0 {
			if runErr == nil || r.Sync != nil {
				fmt.Fprintf(out, "%s already up to date.\n", selection)
			}
			break
		}
		if r.Scope == single && steps[0].Status == "updated" {
			s := steps[0]
			fmt.Fprintf(out, "Rebased %s (%s onto %s)%s\n", s.Reference, s.Source, s.Target, headChange(&s.OldHead, s.NewHead))
			break
		}
		fmt.Fprintln(out, "Rebase for", selection)
		rows := stackTable(out)
		for _, s := range steps {
			fmt.Fprintf(rows, "  %s\t  %s\t onto %s\t  %s", s.Reference, s.Source, s.Target, s.Status)
			reason := s.Message
			if s.BlockingParent != "" {
				reason = "blocked by " + s.BlockingParent
			} else if reason == "" {
				reason = strings.ToLower(strings.ReplaceAll(s.Reason, "_", " "))
			}
			printDetails(rows, &s.OldHead, s.NewHead, reason)
		}
		rows.Flush()
	}

	if p := r.Preflight; p != nil {
		switch p.Status {
		case "passed":
			if _, preview := r.Steps.([]rebaseStep); preview {
				fmt.Fprintln(out, "Local checks passed.")
			}
		case "skipped":
			fmt.Fprintf(out, "Local checks skipped (%s).\n", p.Reason)
		case "blocked", "ignored":
			if p.Status == "blocked" {
				fmt.Fprintln(out, "Local changes block the rebase.")
			} else {
				fmt.Fprintln(out, "Ignoring local commits for this rebase.")
			}
			rows := stackTable(out)
			for _, b := range p.Blockers {
				reason := "ahead of the published source"
				if b.Reason == "unverified_divergence" {
					reason = "history could not be verified"
				}
				fmt.Fprintf(rows, "  %s\t  %s\t  %s\t (local %.8s, published %.8s)\n", b.Reference, b.Branch, reason, b.LocalHead, b.SourceTip)
			}
			rows.Flush()
		}
	}
	if c := r.PendingResolution; c != nil {
		switch c.Status {
		case "CONFLICTS":
			fmt.Fprintf(out, "Conflict on %s while rebasing %s onto %s at %.8s.\n", c.Reference, c.SourceBranch, c.TargetBranch, c.Commit)
			for _, path := range c.Paths {
				fmt.Fprintln(out, " ", path)
			}
			if c.NextCommand != "" {
				fmt.Fprintln(out, "Next command  ", c.NextCommand)
			}
		case "UNSUPPORTED":
			fmt.Fprintf(out, "Cannot rebase %s onto %s. %s\n", c.SourceBranch, c.TargetBranch, c.Message)
		}
	}
	if r.Sync != nil {
		r.Sync.print(out, "")
	}
}
