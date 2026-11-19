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
	command := func(use, short string, args cobra.PositionalArgs, run func(*stackRepo, *cobra.Command, []string) error) *cobra.Command {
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
		group.AddCommand(cmd)
		return cmd
	}
	init := command("init <branch> [branch...]", "Register a chain of branches", cobra.MinimumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		base, _ := cmd.Flags().GetString("base")
		return s.register(true, args, base, cmd.OutOrStdout())
	})
	init.Flags().String("base", "", "Base branch (defaults to the local origin/HEAD)")
	add := command("add <branch>", "Register a child of a stack branch", cobra.ExactArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		parent, _ := cmd.Flags().GetString("parent")
		return s.register(false, args, parent, cmd.OutOrStdout())
	})
	add.Flags().String("parent", "", "Parent branch (defaults to the recorded parent or current branch)")
	command("list", "List local stack roots", cobra.NoArgs, func(s *stackRepo, cmd *cobra.Command, args []string) error {
		for _, root := range s.Layers.children("") {
			fmt.Fprintln(cmd.OutOrStdout(), root)
		}
		return nil
	})
	view := command("view [branch]", "Show the tree containing a branch", cobra.MaximumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		member, err := s.member(args)
		if err != nil {
			return err
		}
		head, err := stackHead(s.dir)
		if err != nil {
			return err
		}
		return s.view(member, head, cmd.OutOrStdout())
	})
	view.Aliases = []string{"show"}
	rebase := command("rebase [branch]", "Rebase a stack in parent-first order", cobra.MaximumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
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
	command("remove <branch>", "Remove a landed layer and reconnect its children", cobra.ExactArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		return s.remove(args[0])
	})
	command("unstack [branch]", "Forget the stack containing a branch", cobra.MaximumNArgs(1), func(s *stackRepo, cmd *cobra.Command, args []string) error {
		member, err := s.member(args)
		if err != nil {
			return err
		}
		var names []string
		s.Layers.walk(s.Layers.root(member), func(name string) { names = append(names, name) })
		for _, name := range names {
			delete(s.Layers, name)
		}
		return s.checkpoint()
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
	if _, ok := s.Layers[name]; !ok {
		return "", fmt.Errorf("branch %q does not belong to a stack", name)
	}
	return name, nil
}
