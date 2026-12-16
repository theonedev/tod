package main

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

var errStackBoundary = errors.New("uncertain replay boundary")

func repairRange(child, parent string) error {
	return fmt.Errorf("%w for %q onto %q: rebase %q onto %q keeping only its own changes, then retry registration (tod stack add %s for a registered branch)", errStackBoundary, child, parent, child, parent, stackArgument(child))
}

func registrationFork(dir, child, parent, tip, destTip string) (string, error) {
	onPath, err := firstParent(dir, destTip, tip)
	if err != nil || onPath {
		return destTip, err
	}
	// A parent merged through a side branch is not the start of the
	// child's own first-parent history.
	contained, err := ancestor(dir, destTip, tip)
	if err != nil {
		return "", err
	}
	if contained {
		return "", repairRange(child, parent)
	}
	fork, err := optionalGit(dir, "merge-base", "--fork-point", "refs/heads/"+parent, tip)
	if err != nil {
		return "", err
	}
	if fork == "" {
		fork, err = optionalGit(dir, "merge-base", "--all", destTip, tip)
		if err != nil {
			return "", err
		}
		if len(strings.Fields(fork)) != 1 {
			return "", repairRange(child, parent)
		}
		// A merge into the parent through a side branch is not evidence
		// that the child branched from that side branch.
		if ok, err := firstParent(dir, fork, destTip); err != nil {
			return "", err
		} else if !ok {
			return "", repairRange(child, parent)
		}
	}
	if ok, err := firstParent(dir, fork, tip); err != nil || ok {
		return fork, err
	}
	return "", repairRange(child, parent)
}

// Follow the recorded boundary through landed layers. The child may already
// include more of a landed parent's work than it did at registration.
func replayFork(dir string, tree stackTree, name, tip string) (string, error) {
	layer := tree[name]
	fork := layer.Fork
	for parent := layer.ForkParent; tree[parent].Merged; parent = tree[parent].Parent {
		end := tree[parent].LandedTip
		if end == "" {
			return "", repairRange(name, tree.destination(name))
		}
		// The fork may predate parent commits subsequently incorporated
		// by the child. Never replay those commits after a squash merge.
		common, err := optionalGit(dir, "merge-base", "--all", end, tip)
		if err != nil {
			return "", err
		}
		if len(strings.Fields(common)) != 1 {
			return "", repairRange(name, tree.destination(name))
		}
		onPath, err := firstParent(dir, common, tip)
		if err != nil {
			return "", err
		}
		if !onPath {
			return "", repairRange(name, tree.destination(name))
		}
		later, err := firstParent(dir, fork, common)
		if err != nil {
			return "", err
		}
		if later || common == end {
			if before, err := firstParent(dir, common, fork); err != nil {
				return "", err
			} else if !before {
				fork = common
			} else if common == end && fork != end {
				// The recorded fork can include parent work which never
				// landed. Replay that work as well unless the destination
				// already contains it.
				destination, err := branchTip(dir, tree.destination(name))
				if err != nil {
					return "", err
				}
				contains, err := ancestor(dir, fork, destination)
				if err != nil {
					return "", err
				}
				if !contains {
					fork = end
				}
			}
		} else if parent == layer.ForkParent {
			// The landed branch was rewritten. An older common ancestor
			// alone cannot identify where the child's work begins.
			return "", repairRange(name, tree.destination(name))
		}
	}
	onPath, err := firstParent(dir, fork, tip)
	if err != nil {
		return "", err
	}
	if !onPath {
		return "", repairRange(name, tree.destination(name))
	}
	if layer.ForkParent == tree.destination(name) {
		// The child may have incorporated newer parent commits since its
		// last stack rebase. A subsequent parent amend leaves those old
		// commits in its reflog, so exclude them from the child's replay.
		candidate, err := optionalGit(dir, "merge-base", "--fork-point", "refs/heads/"+layer.ForkParent, tip)
		if err != nil {
			return "", err
		}
		if candidate != "" && candidate != fork {
			for _, path := range [][2]string{{fork, candidate}, {candidate, tip}} {
				onPath, err := firstParent(dir, path[0], path[1])
				if err != nil {
					return "", err
				}
				if !onPath {
					return fork, nil
				}
			}
			fork = candidate
		}
	}
	return fork, nil
}

var simpleStackArgument = regexp.MustCompile(`^[a-zA-Z0-9_./-]+$`)

func stackArgument(arg string) string {
	if simpleStackArgument.MatchString(arg) {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
}

func sortedStackNames(set map[string]bool) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *stackRepo) addTrunks(names []string) error {
	tips, err := localStackTips(s.dir)
	if err != nil {
		return err
	}
	for _, name := range names {
		if tips[name] == "" {
			return fmt.Errorf("trunk %q must be a local branch with a commit", name)
		}
	}
	for _, name := range names {
		s.Trunks[name] = true
	}
	return s.save()
}

func (s *stackRepo) removeTrunks(names []string) error {
	layers := make(map[string]bool)
	// Select all affected stacks before removing any boundaries so nested
	// trunks can be removed together in either order.
	for _, name := range names {
		if !s.Trunks[name] {
			continue
		}
		for _, child := range s.Layers.children(name) {
			_, stack, err := s.stack(child)
			if err != nil {
				return err
			}
			for _, layer := range stack[1:] {
				layers[layer] = true
			}
		}
	}
	for layer := range layers {
		delete(s.Layers, layer)
	}
	for _, name := range names {
		delete(s.Trunks, name)
	}
	return s.checkpoint()
}

func (s *stackRepo) stackSelectors() []string {
	selectors := make(map[string]bool)
	for name, layer := range s.Layers {
		if s.Trunks[layer.Parent] {
			selectors[name] = true
		}
	}
	return sortedStackNames(selectors)
}

// Project the selected stack with its trunk as a root, regardless of the
// trunk's relationship and landed status in an upstream stack.
func (s *stackRepo) stack(member string) (stackTree, []string, error) {
	trunk, first := member, ""
	for parent := s.Layers[trunk].Parent; parent != ""; parent = s.Layers[trunk].Parent {
		first, trunk = trunk, parent
		if s.Trunks[trunk] {
			break
		}
	}
	if !s.Trunks[trunk] {
		return nil, nil, fmt.Errorf("branch %q does not belong to a stack with a configured trunk", member)
	}

	children := s.Layers.children(trunk)
	if first != "" {
		children = []string{first}
	} else if len(children) > 1 {
		return nil, nil, fmt.Errorf("branch %q anchors multiple stacks; select one of %s", trunk, strings.Join(children, ", "))
	}
	if len(children) == 0 {
		return nil, nil, fmt.Errorf("branch %q does not belong to a stack", member)
	}

	tree := stackTree{trunk: {}}
	names := []string{trunk}
	var visit func(string)
	visit = func(name string) {
		tree[name] = s.Layers[name]
		names = append(names, name)
		if !s.Trunks[name] {
			for _, child := range s.Layers.children(name) {
				visit(child)
			}
		}
	}
	for _, child := range children {
		visit(child)
	}
	return tree, names, nil
}

func (s *stackRepo) register(child, parent string, out io.Writer) (err error) {
	head, err := stackHead(s.dir)
	if err != nil {
		return err
	}
	layer := s.Layers[child]
	registered := layer.Parent != ""
	if parent == "" {
		parent = layer.Parent
		if parent == "" {
			parent = head
		}
		if parent == "" {
			return fmt.Errorf("no current branch; specify --parent <branch>")
		}
	}

	var created bool
	defer func() {
		if err == nil {
			return
		}
		current, _ := stackHead(s.dir)
		context := fmt.Sprintf("checkout %q in %s", current, s.dir)
		if created {
			context += fmt.Sprintf(", created branch %q", child)
		}
		err = fmt.Errorf("%w (%s, retry: tod stack add %s --parent %s --working-dir %s)",
			err, context, stackArgument(child), stackArgument(parent), stackArgument(s.dir))
	}()

	if err := requireIdle(s.dir); err != nil {
		return err
	}
	for _, name := range []string{parent, child} {
		valid, err := stackGit(s.dir, "check-ref-format", "--branch", name)
		if err != nil || valid != name || name == "@" {
			return fmt.Errorf("invalid branch name %q", name)
		}
	}
	if registered && layer.Parent != parent {
		return fmt.Errorf("branch %q already belongs to a stack with a different relationship", child)
	}
	hasTrunk := false
	for name := parent; name != ""; name = s.Layers[name].Parent {
		if name == child {
			return fmt.Errorf("cycle involving %q", child)
		}
		hasTrunk = hasTrunk || s.Trunks[name]
	}
	if !registered && !s.Trunks[child] && len(s.Layers.children(child)) > 0 {
		return fmt.Errorf("branch %q already anchors a stack; adding a parent would join stacks", child)
	}
	if !hasTrunk {
		return fmt.Errorf("branch %q does not belong to a stack; run tod stack trunk add %s to start a stack there", parent, stackArgument(parent))
	}

	local, err := localStackTips(s.dir)
	if err != nil {
		return err
	}
	dest := parent
	var tree stackTree
	if registered {
		tree, _, err = s.stack(child)
		if err != nil {
			return err
		}
		dest = tree.destination(child)
	}
	destTip := local[dest]
	if destTip == "" {
		return fmt.Errorf("restore missing parent branch %q first", dest)
	}
	tip := local[child]
	switch {
	case registered && tip == "":
		return fmt.Errorf("restore missing registered branch %q first", child)
	case registered && !layer.Merged:
		// Repair a stale boundary only when a manual rebase establishes it.
		_, boundaryErr := replayFork(s.dir, tree, child, tip)
		if (boundaryErr == nil || errors.Is(boundaryErr, errStackBoundary)) && (boundaryErr != nil || layer.ForkParent != dest) {
			onPath, err := firstParent(s.dir, destTip, tip)
			if err != nil {
				return err
			}
			if onPath {
				layer.Fork, layer.ForkParent = destTip, dest
				boundaryErr = nil
			}
		}
		if boundaryErr != nil {
			return boundaryErr
		}
	case !registered:
		fork := destTip
		if tip != "" {
			fork, err = registrationFork(s.dir, child, dest, tip, destTip)
			if err != nil {
				return err
			}
		}
		layer = stackLayer{Parent: parent, Fork: fork, ForkParent: dest}
	}

	owners, err := worktreeOwners(s.dir)
	if err != nil {
		return err
	}
	var other string
	for _, path := range owners[child] {
		if path != s.dir {
			other = path
			break
		}
	}
	newBranch := tip == ""
	if newBranch {
		if paths := owners[child]; len(paths) > 0 {
			return fmt.Errorf("branch %q has an unborn checkout in %s", child, strings.Join(paths, ", "))
		}
		tip = destTip
	}
	checkout := other == "" && child != head
	if checkout {
		if err := checkRegistrationCheckout(s.dir, tip); err != nil {
			return err
		}
	}
	if newBranch {
		if err := updateStackRefs(s.dir, fmt.Sprintf("create refs/heads/%s %s\n", child, tip)); err != nil {
			return err
		}
		created = true
	}
	if checkout {
		if err := stackCheckout(s.dir, child); err != nil {
			return err
		}
	}
	s.Layers[child] = layer
	if err := s.checkpoint(); err != nil {
		return err
	}
	if other != "" {
		fmt.Fprintf(out, "%s is checked out in %s\n", child, other)
	}
	return nil
}

func (s *stackRepo) remove(name string) error {
	layer, ok := s.Layers[name]
	if !ok || layer.Parent == "" {
		return fmt.Errorf("can only remove a stack layer with a parent; got %q", name)
	}
	tips, err := localStackTips(s.dir)
	if err != nil {
		return err
	}
	tree, _, err := s.stack(name)
	if err != nil {
		return err
	}
	var descendants []string
	tree.walk(name, func(branch string) { descendants = append(descendants, branch) })
	descendants = descendants[1:]
	if !layer.Merged {
		landed := tips[name]
		if landed == "" {
			landed, err = s.inferRemovedTip(name, descendants)
			if err != nil {
				return err
			}
		}
		layer.Merged, layer.LandedTip = true, landed
		tree[name] = layer
	}
	// Fold the removed layer's boundary into any descendants that still
	// depend on it before changing the tree's parent links.
	for _, child := range descendants {
		entry := tree[child]
		parent := entry.ForkParent
		for parent != name && tree[parent].Merged {
			parent = tree[parent].Parent
		}
		if parent != name {
			continue
		}
		if entry.Merged {
			entry.ForkParent = ""
			tree[child] = entry
			continue
		}
		dest := tree.destination(child)
		if tips[child] == "" {
			return fmt.Errorf("restore missing branch %q before removing %q", child, name)
		}
		entry.Fork, err = replayFork(s.dir, tree, child, tips[child])
		if errors.Is(err, errStackBoundary) && tips[dest] != "" {
			// A manual rebase can already have established the new boundary.
			onPath, checkErr := firstParent(s.dir, tips[dest], tips[child])
			if checkErr != nil {
				return checkErr
			}
			if onPath {
				entry.Fork, err = tips[dest], nil
			}
		}
		if errors.Is(err, errStackBoundary) {
			return fmt.Errorf("%w for %q onto %q: rebase the child keeping only its own changes, then retry tod stack remove %s",
				errStackBoundary, child, dest, stackArgument(name))
		}
		if err != nil {
			return err
		}
		entry.ForkParent = dest
		tree[child] = entry
	}
	for _, child := range tree.children(name) {
		entry := tree[child]
		entry.Parent = layer.Parent
		tree[child] = entry
	}
	for _, child := range descendants {
		s.Layers[child] = tree[child]
	}
	delete(s.Layers, name)
	if s.Layers[layer.Parent].Parent == "" && len(s.Layers.children(layer.Parent)) == 0 {
		delete(s.Layers, layer.Parent)
	}
	return s.checkpoint()
}

func (s *stackRepo) unstack(member string) error {
	_, names, err := s.stack(member)
	if err != nil {
		return err
	}
	for _, layer := range names[1:] {
		delete(s.Layers, layer)
	}
	if trunk := names[0]; s.Layers[trunk].Parent == "" {
		delete(s.Layers, trunk)
	}
	return s.checkpoint()
}

func (s *stackRepo) inferRemovedTip(name string, descendants []string) (string, error) {
	var tip string
	for _, child := range descendants {
		layer := s.Layers[child]
		if layer.ForkParent != name {
			continue
		}
		fork := layer.Fork
		if tip == "" {
			tip = fork
			continue
		}
		if later, err := firstParent(s.dir, tip, fork); err != nil {
			return "", err
		} else if later {
			tip = fork
		} else if earlier, err := firstParent(s.dir, fork, tip); err != nil {
			return "", err
		} else if !earlier {
			return "", fmt.Errorf("child fork points disagree; restore missing branch %q before removing it", name)
		}
	}
	return tip, nil
}

// Discover landed branches against the original tips in parent-first order.
// Missing branches outside the selected replay ranges do not block a run.
func discoverLanded(dir string, tree stackTree, names []string, tips map[string]string) error {
	for _, name := range names {
		layer := tree[name]
		tip, destTip := tips[name], tips[tree.destination(name)]
		if layer.Parent == "" || layer.Merged || tip == "" || tip == layer.Fork || destTip == "" {
			continue
		}
		landed, err := ancestor(dir, tip, destTip)
		if err != nil {
			return err
		}
		if landed {
			beyond, err := ancestor(dir, layer.Fork, tip)
			if err != nil {
				return err
			}
			if beyond {
				layer.Merged, layer.LandedTip = true, tip
				tree[name] = layer
			}
		}
	}
	return nil
}

func (s *stackRepo) inspect(member string, tips map[string]string) (stackTree, []string, error) {
	tree, names, err := s.stack(member)
	if err != nil {
		return nil, nil, err
	}
	if s.Run != nil {
		// Use the plan's landed status for the stack being rebased.
		for _, name := range names[1:] {
			tree[name] = s.Run.Planned[name]
		}
		inRun := false
		for _, step := range s.Run.Steps {
			layer := tree[step.Branch]
			if layer.Parent == "" {
				continue
			}
			inRun = true
			if step.Result != "" {
				layer.Fork, layer.ForkParent = step.Onto, step.Parent
				tree[step.Branch] = layer
			}
		}
		if inRun {
			return tree, names, nil
		}
	}
	return tree, names, discoverLanded(s.dir, tree, names, tips)
}

func (s *stackRepo) view(members []string, out io.Writer) error {
	if len(members) == 0 {
		return nil
	}
	head, err := stackHead(s.dir)
	if err != nil {
		return err
	}
	tips, err := localStackTips(s.dir)
	if err != nil {
		return err
	}
	for i, member := range members {
		if i > 0 {
			fmt.Fprintln(out)
		}
		if err := s.renderStack(member, head, tips, out); err != nil {
			return err
		}
	}
	return nil
}

func (s *stackRepo) renderStack(member, head string, tips map[string]string, out io.Writer) error {
	tree, names, err := s.inspect(member, tips)
	if err != nil {
		return err
	}
	status := map[string]string{}
	depth := map[string]int{}
	for _, name := range names {
		layer := tree[name]
		dest := tree.destination(name)
		if layer.Parent != "" {
			depth[name] = depth[layer.Parent] + 1
		}
		label := ""
		switch {
		case layer.Merged:
			label = "merged"
		case tips[name] == "":
			label = "missing"
		case dest == "":
		case tips[dest] == "":
			label = "parent missing"
		default:
			fork, err := replayFork(s.dir, tree, name, tips[name])
			if err != nil {
				if !errors.Is(err, errStackBoundary) {
					return err
				}
				contains, err := ancestor(s.dir, tips[name], tips[dest])
				if err != nil {
					return err
				}
				if contains {
					label = "needs rebase"
				} else {
					label = "check ancestry"
				}
			} else {
				action, err := stackRebaseAction(s.dir, tips[name], tips[dest], fork)
				if err != nil {
					return err
				}
				if action != "keep" || status[dest] == "needs rebase" {
					label = "needs rebase"
				}
				if slices.Contains([]string{"check ancestry", "check ancestor", "parent missing"}, status[dest]) {
					label = "check ancestor"
				}
			}
		}
		status[name] = label
		mark := " "
		if name == head {
			mark = "*"
		}
		fmt.Fprintf(out, "%s %s%s", mark, strings.Repeat("  ", depth[name]), name)
		if label != "" {
			fmt.Fprintf(out, " [%s]", label)
		}
		fmt.Fprintln(out)
	}
	return nil
}
