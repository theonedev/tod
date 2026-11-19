package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

var errStackBoundary = errors.New("uncertain replay boundary")

func repairRange(child, parent string) error {
	return fmt.Errorf("%w for %q onto %q: rebase %q onto %q keeping only its own changes, then retry registration (tod stack add %s for a registered branch)", errStackBoundary, child, parent, child, parent, stackArgument(child))
}

func registrationFork(dir, child, parent, tip, base string, parentExists bool) (string, error) {
	onPath, err := firstParent(dir, base, tip)
	if err != nil || onPath {
		return base, err
	}
	// A parent merged through a side branch is not the start of the
	// child's own first-parent history.
	contained, err := ancestor(dir, base, tip)
	if err != nil {
		return "", err
	}
	if contained {
		return "", repairRange(child, parent)
	}
	var fork string
	if parentExists {
		fork, err = optionalGit(dir, "merge-base", "--fork-point", "refs/heads/"+parent, tip)
		if err != nil {
			return "", err
		}
	}
	if fork == "" {
		fork, err = optionalGit(dir, "merge-base", "--all", base, tip)
		if err != nil {
			return "", err
		}
		if len(strings.Fields(fork)) != 1 {
			return "", repairRange(child, parent)
		}
		// A merge into the parent through a side branch is not evidence
		// that the child branched from that side branch.
		if ok, err := firstParent(dir, fork, base); err != nil {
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

func (s *stackRepo) register(init bool, branches []string, parent string, out io.Writer) (err error) {
	head, err := stackHead(s.dir)
	if err != nil {
		return err
	}
	child := branches[0]
	originalParent := parent
	var created []string
	defer func() {
		if err == nil {
			return
		}
		current, _ := stackHead(s.dir)
		context := fmt.Sprintf("checkout %q in %s, created branches %v", current, s.dir, created)
		if originalParent != "" {
			cmd, flag := "add", "--parent"
			if init {
				cmd, flag = "init", "--base"
			}
			parts := []string{"tod", "stack", cmd}
			for _, b := range branches {
				parts = append(parts, stackArgument(b))
			}
			parts = append(parts, flag, stackArgument(originalParent), "--working-dir", stackArgument(s.dir))
			context += ", retry: " + strings.Join(parts, " ")
		}
		err = fmt.Errorf("%w (%s)", err, context)
	}()
	if parent == "" {
		switch {
		case init:
			ref, err := optionalGit(s.dir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
			parent = strings.TrimPrefix(ref, "refs/remotes/origin/")
			if err != nil || parent == "" || parent == ref {
				return fmt.Errorf("could not determine the local default branch; specify --base <branch>")
			}
			if tip, err := branchTip(s.dir, parent); err != nil || tip == "" {
				return fmt.Errorf("default branch %q is unavailable locally; specify --base <branch>", parent)
			}
		case s.Layers[child].Parent != "":
			parent = s.Layers[child].Parent
		default:
			parent = head
			if parent == "" {
				return fmt.Errorf("no current branch; specify --parent <branch>")
			}
		}
	}
	originalParent = parent
	if err := requireIdle(s.dir); err != nil {
		return err
	}
	for _, name := range append([]string{parent}, branches...) {
		valid, err := stackGit(s.dir, "check-ref-format", "--branch", name)
		if err != nil || valid != name || name == "@" {
			return fmt.Errorf("invalid branch name %q", name)
		}
	}
	tree := maps.Clone(s.Layers)
	if _, ok := tree[parent]; !ok {
		tree[parent] = stackLayer{}
	}
	type newBranch struct{ name, tip string }
	var create []newBranch
	local, err := localStackTips(s.dir)
	if err != nil {
		return err
	}
	planned := maps.Clone(local)
	seen := map[string]bool{parent: true}
	for _, name := range branches {
		if seen[name] {
			return fmt.Errorf("cycle involving %q", name)
		}
		seen[name] = true
		layer, exists := tree[name]
		if exists && layer.Parent != parent {
			return fmt.Errorf("branch %q already belongs to a stack with a different relationship", name)
		}
		dest := parent
		if exists && tree[parent].Merged {
			dest = tree.destination(name)
		}
		base := planned[dest]
		if base == "" {
			return fmt.Errorf("restore missing parent branch %q first", dest)
		}
		tip := local[name]
		switch {
		case exists && tip == "":
			return fmt.Errorf("restore missing registered branch %q first", name)
		case exists && !layer.Merged:
			// Preserve valid registrations; only replace a stale boundary
			// when the manual rebase establishes a provable new one.
			_, boundaryErr := replayFork(s.dir, tree, name, tip)
			if !init && (boundaryErr == nil || errors.Is(boundaryErr, errStackBoundary)) && (boundaryErr != nil || layer.ForkParent != dest) {
				ok, err := firstParent(s.dir, base, tip)
				if err != nil {
					return err
				}
				if ok {
					layer.Fork, layer.ForkParent = base, dest
					tree[name] = layer
					boundaryErr = nil
				}
			}
			if boundaryErr != nil {
				return boundaryErr
			}
		case !exists:
			var fork string
			if tip == "" {
				tip, fork = base, base
				create = append(create, newBranch{name, tip})
			} else {
				fork, err = registrationFork(s.dir, name, dest, tip, base, local[dest] != "")
				if err != nil {
					return err
				}
			}
			tree[name] = stackLayer{Parent: parent, Fork: fork, ForkParent: dest}
		}
		planned[name] = tip
		parent = name
	}
	last := branches[len(branches)-1]
	owners, err := worktreeOwners(s.dir)
	if err != nil {
		return err
	}
	for _, b := range create {
		if paths := owners[b.name]; len(paths) > 0 {
			return fmt.Errorf("branch %q has an unborn checkout in %s", b.name, strings.Join(paths, ", "))
		}
	}
	other := ""
	for _, path := range owners[last] {
		if path != s.dir {
			other = path
			break
		}
	}
	if other == "" && last != head {
		if err := checkRegistrationCheckout(s.dir, planned[last]); err != nil {
			return err
		}
	}
	// Let Git validate all ref names (including file/directory conflicts)
	// together before publishing any of the new refs.
	if len(create) > 0 {
		var input strings.Builder
		for _, b := range create {
			fmt.Fprintf(&input, "create refs/heads/%s %s\n", b.name, b.tip)
		}
		if err := updateStackRefs(s.dir, input.String()); err != nil {
			return err
		}
		for _, b := range create {
			created = append(created, b.name)
		}
	}
	if other == "" && last != head {
		if err := stackCheckout(s.dir, last); err != nil {
			return err
		}
	}
	s.Layers = tree
	if err := s.checkpoint(); err != nil {
		return err
	}
	if other != "" {
		fmt.Fprintf(out, "%s is checked out in %s\n", last, other)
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
	tree := maps.Clone(s.Layers)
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
	delete(tree, name)
	if tree[layer.Parent].Parent == "" && len(tree.children(layer.Parent)) == 0 {
		delete(tree, layer.Parent)
	}
	s.Layers = tree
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
		tip, base := tips[name], tips[tree.destination(name)]
		if layer.Parent == "" || layer.Merged || tip == "" || tip == layer.Fork || base == "" {
			continue
		}
		landed, err := ancestor(dir, tip, base)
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

func (s *stackRepo) inspect(member string) (stackTree, []string, map[string]string, error) {
	tree := maps.Clone(s.Layers)
	if _, ok := tree[member]; !ok {
		return nil, nil, nil, fmt.Errorf("branch %q does not belong to a stack", member)
	}
	var names []string
	tree.walk(tree.root(member), func(name string) { names = append(names, name) })
	tips, err := localStackTips(s.dir)
	if err != nil {
		return nil, nil, nil, err
	}
	if s.Run != nil {
		// An interrupted run has already classified the original graph.
		// Show its completed fork updates without rediscovering landed
		// layers from a mixture of old and rebased tips.
		tree = maps.Clone(s.Run.Planned)
		for _, step := range s.Run.Steps {
			if step.Result != "" {
				layer := tree[step.Branch]
				layer.Fork, layer.ForkParent = step.Onto, step.Parent
				tree[step.Branch] = layer
			}
		}
		return tree, names, tips, nil
	}
	return tree, names, tips, discoverLanded(s.dir, tree, names, tips)
}

func (s *stackRepo) view(member, head string, out io.Writer) error {
	tree, names, tips, err := s.inspect(member)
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
