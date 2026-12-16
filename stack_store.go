package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Roots have no parent. ForkParent identifies the active destination against
// which Fork was last established, even if the immediate parent later lands.
type stackLayer struct {
	Parent     string `json:"parent,omitempty"`
	Fork       string `json:"fork,omitempty"`
	ForkParent string `json:"forkParent,omitempty"`
	Merged     bool   `json:"merged,omitempty"`
	LandedTip  string `json:"landedTip,omitempty"`
}

type stackTree map[string]stackLayer

func (t stackTree) children(parent string) []string {
	var names []string
	for name, layer := range t {
		if layer.Parent == parent {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func (t stackTree) walk(name string, visit func(string)) {
	visit(name)
	for _, child := range t.children(name) {
		t.walk(child, visit)
	}
}

func (t stackTree) destination(name string) string {
	parent := t[name].Parent
	for t[parent].Merged {
		parent = t[parent].Parent
	}
	return parent
}

type stackState struct {
	Layers stackTree       `json:"layers"`
	Trunks map[string]bool `json:"trunks,omitempty"`
	Run    *stackRun       `json:"rebase,omitempty"`
}

type stackRepo struct {
	dir, file string
	stackState
}

func openStack(dir string, write bool) (*stackRepo, func(), error) {
	root, err := stackGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil, err
	}
	common, err := stackGit(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, nil, err
	}
	s := &stackRepo{dir: root, file: filepath.Join(common, "tod-stack.json")}
	close := func() {}
	if write {
		lock, err := os.OpenFile(s.file+".lock", os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return nil, nil, err
		}
		if err := lockStack(lock); err != nil {
			lock.Close()
			return nil, nil, fmt.Errorf("could not lock stack metadata (another stack command may be running): %w", err)
		}
		close = func() { lock.Close() }
	}
	data, err := os.ReadFile(s.file)
	if os.IsNotExist(err) {
		s.Layers = stackTree{}
		err = nil
	} else if err == nil {
		err = json.Unmarshal(data, &s.stackState)
	}
	if err != nil {
		close()
		return nil, nil, err
	}
	if s.Trunks == nil {
		s.Trunks = make(map[string]bool)
	}
	return s, close, nil
}

// A linked checkout can be moved or its old directory reused by another
// repository while a rebase is paused.
func (s *stackRepo) checkWorktree(dir, branch string) error {
	common, err := stackGit(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || filepath.Clean(common) != filepath.Dir(s.file) {
		return fmt.Errorf("worktree %s for %q is unavailable or belongs to another repository", dir, branch)
	}
	root, err := stackGit(dir, "rev-parse", "--show-toplevel")
	if err != nil || root != dir {
		return fmt.Errorf("worktree %s for %q has moved", dir, branch)
	}
	return nil
}

func (s *stackRepo) save() error {
	f, err := os.CreateTemp(filepath.Dir(s.file), "tod-stack-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(&s.stackState)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.file)
}

// Keep recorded commits reachable across Git maintenance, including landed
// tips whose local branches have been deleted.
func (s *stackRepo) checkpoint() error {
	const prefix = "refs/tod/stack/objects/"
	pins := map[string]bool{}
	pinLayers := func(tree stackTree) {
		for _, layer := range tree {
			pins[layer.Fork] = true
			pins[layer.LandedTip] = true
		}
	}
	pinLayers(s.Layers)
	if s.Run != nil {
		pinLayers(s.Run.Planned)
		for _, tip := range s.Run.Tips {
			pins[tip] = true
		}
	}
	delete(pins, "")
	existing, err := stackGit(s.dir, "for-each-ref", "--format=%(objectname)", prefix)
	if err != nil {
		return err
	}
	var add, remove strings.Builder
	for _, oid := range strings.Fields(existing) {
		if !pins[oid] {
			fmt.Fprintf(&remove, "delete %s%s %s\n", prefix, oid, oid)
		}
		delete(pins, oid)
	}
	for oid := range pins {
		fmt.Fprintf(&add, "create %s%s %s\n", prefix, oid, oid)
	}
	if add.Len() != 0 {
		if err := updateStackRefs(s.dir, add.String()); err != nil {
			return err
		}
	}
	if err := s.save(); err != nil {
		return err
	}
	if remove.Len() != 0 {
		return updateStackRefs(s.dir, remove.String())
	}
	return nil
}
