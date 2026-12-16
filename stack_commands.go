package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newStackCommand() *cobra.Command {
	group := &cobra.Command{
		Use:               "stack",
		Short:             "Manage local Git branch stacks",
		Args:              cobra.NoArgs,
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE:              func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	group.PersistentFlags().String("working-dir", ".", "Git working directory")
	command := func(parent *cobra.Command, use, short string, args cobra.PositionalArgs, run func(*stackRepo, *cobra.Command, []string) error) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
			write := cmd.Name() != "list" && cmd.Name() != "view"
			s, close, err := openStack(workingDirOf(cmd), write)
			if err != nil {
				return err
			}
			defer close()
			if write && s.Run != nil && cmd.Name() != "rebase" {
				return fmt.Errorf("a stack rebase is in progress; run tod stack rebase --continue or tod stack rebase --abort")
			}
			return run(s, cmd, args)
		}}
		parent.AddCommand(cmd)
		return cmd
	}
	trunk := &cobra.Command{
		Use:   "trunk",
		Short: "Manage trunk branches for local stacks",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	group.AddCommand(trunk)
	command(trunk, "list", "List configured trunks", cobra.NoArgs, func(s *stackRepo, cmd *cobra.Command, _ []string) error {
		for _, name := range sortedStackNames(s.Trunks) {
			fmt.Fprintln(cmd.OutOrStdout(), name)
		}
		return nil
	})
	command(trunk, "add <branch> [branch...]", "Mark local branches as trunks", cobra.MinimumNArgs(1), func(s *stackRepo, _ *cobra.Command, args []string) error {
		return s.addTrunks(args)
	})
	command(trunk, "remove <branch> [branch...]", "Unmark trunks and forget the stacks they anchor", cobra.MinimumNArgs(1), func(s *stackRepo, _ *cobra.Command, args []string) error {
		return s.removeTrunks(args)
	})
	add := command(group, "add <branch>", "Start or extend a stack", cobra.ExactArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		parent, _ := cmd.Flags().GetString("parent")
		return s.register(args[0], parent, cmd.OutOrStdout())
	})
	add.Flags().String("parent", "", "Parent branch (defaults to the recorded parent or current branch)")
	command(group, "list", "Show all local stacks as trees", cobra.NoArgs, func(s *stackRepo, cmd *cobra.Command, _ []string) error {
		return s.view(s.stackSelectors(), cmd.OutOrStdout())
	})
	view := command(group, "view [branch]", "Show the stack selected by a branch", cobra.MaximumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		member, err := s.member(args)
		if err != nil {
			return err
		}
		return s.view([]string{member}, cmd.OutOrStdout())
	})
	view.Aliases = []string{"show"}
	rebase := command(group, "rebase [branch]", "Rebase a stack in parent-first order", cobra.MaximumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		cont, _ := cmd.Flags().GetBool("continue")
		abort, _ := cmd.Flags().GetBool("abort")
		up, _ := cmd.Flags().GetBool("upstack")
		down, _ := cmd.Flags().GetBool("downstack")
		if cont || abort {
			if len(args) > 0 {
				return fmt.Errorf("recovery uses the original branch selection")
			}
			if s.Run == nil {
				return fmt.Errorf("no stack rebase in progress")
			}
			if abort {
				return s.abort()
			}
			return s.advance()
		}
		if s.Run != nil {
			return fmt.Errorf("a stack rebase is in progress; run tod stack rebase --continue or tod stack rebase --abort")
		}
		member, err := s.member(args)
		if err != nil {
			return err
		}
		return s.startRebase(member, up, down)
	})
	rebase.Aliases = []string{"restack"}
	rebase.Flags().Bool("upstack", false, "Select the branch and its descendants")
	rebase.Flags().Bool("downstack", false, "Select the branch and its ancestors")
	rebase.Flags().Bool("continue", false, "Continue the interrupted stack rebase")
	rebase.Flags().Bool("abort", false, "Undo the interrupted stack rebase")
	rebase.MarkFlagsMutuallyExclusive("continue", "abort")
	for _, scope := range []string{"upstack", "downstack"} {
		for _, action := range []string{"continue", "abort"} {
			rebase.MarkFlagsMutuallyExclusive(scope, action)
		}
	}
	command(group, "remove <branch>", "Remove a landed layer and reconnect its children in the stack", cobra.ExactArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		return s.remove(args[0])
	})
	command(group, "unstack [branch]", "Forget the stack selected by a branch", cobra.MaximumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		member, err := s.member(args)
		if err != nil {
			return err
		}
		return s.unstack(member)
	})
	return group
}

func (s *stackRepo) member(args []string) (string, error) {
	var name string
	if len(args) > 0 {
		name = args[0]
	} else {
		var err error
		name, err = stackHead(s.dir)
		if err != nil {
			return "", err
		}
		if name == "" {
			return "", fmt.Errorf("detached HEAD; specify a stack branch")
		}
	}
	return name, nil
}
