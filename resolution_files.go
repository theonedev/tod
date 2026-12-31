package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

type gitFile struct {
	Mode    int    `json:"mode"`
	Content []byte `json:"content"`
}

type fileStages struct {
	Base   *gitFile `json:"base"`
	Ours   *gitFile `json:"ours"`
	Theirs *gitFile `json:"theirs"`
}

type conflict struct {
	Token   string                `json:"token"`
	Commit  string                `json:"commit"`
	Files   map[string]fileStages `json:"files"`
	Changes map[string]*gitFile   `json:"changes"`
}

type answer struct {
	Token string              `json:"token"`
	Files map[string]*gitFile `json:"files"`
}

func (c *conflict) paths() []string {
	var paths []string
	for path := range c.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func (c *conflict) managed() []string {
	paths := c.paths()
	for path := range c.Changes {
		paths = append(paths, path)
	}
	return paths
}

func (file *gitFile) permissions() fs.FileMode {
	if file.Mode == 0100755 {
		return 0755
	}
	return 0644
}

// Check every component, including the leaf. Git paths use forward slashes
// even on Windows. Never follow symlinks or replace a directory with a file.
func (r *stackRepo) resolutionPath(name string) (string, error) {
	if !fs.ValidPath(name) || name == "." || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:\x00") {
		return "", fmt.Errorf("unsafe resolution path %q", name)
	}
	path := r.dir
	for _, part := range strings.Split(name, "/") {
		if strings.EqualFold(strings.TrimRight(part, " ."), ".git") || strings.EqualFold(part, "git~1") {
			return "", fmt.Errorf("resolution path enters Git metadata: %q", name)
		}
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		leaf := path == filepath.Join(r.dir, filepath.FromSlash(name))
		if leaf && !info.Mode().IsRegular() || !leaf && !info.IsDir() {
			return "", fmt.Errorf("unsafe file, directory or symlink at %q", path)
		}
	}
	return path, nil
}

func (r *stackRepo) validateConflict(c *conflict, target string) error {
	if c == nil || len(c.Files) == 0 || c.Token == "" {
		return fmt.Errorf("missing conflict paths or token")
	}
	for _, path := range c.managed() {
		if _, err := r.resolutionPath(path); err != nil {
			return err
		}
		stages := c.Files[path]
		for _, file := range []*gitFile{stages.Base, stages.Ours, stages.Theirs, c.Changes[path]} {
			if file != nil && file.Mode != 0100644 && file.Mode != 0100755 {
				return fmt.Errorf("unsupported file mode %o at %s", file.Mode, path)
			}
		}
	}
	// Validate against the future tree as well as the present worktree.
	tree, err := r.raw(nil, "ls-tree", "-rtz", target)
	if err != nil {
		return err
	}
	modes := map[string]string{}
	for _, entry := range strings.Split(string(tree), "\x00") {
		if meta, name, ok := strings.Cut(entry, "\t"); ok {
			modes[name] = strings.Fields(meta)[0]
		}
	}
	for _, name := range c.managed() {
		if mode := modes[name]; mode != "" && mode != "100644" && mode != "100755" {
			return fmt.Errorf("unsafe target mode for %q", name)
		}
		for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
			if mode := modes[filepath.ToSlash(parent)]; mode != "" && mode != "040000" {
				return fmt.Errorf("target path traverses a file or symlink at %s", parent)
			}
		}
	}
	return nil
}

func (s fileStages) workingFile() (*gitFile, bool, error) {
	if s.Ours == nil {
		return s.Theirs, false, nil
	}
	if s.Theirs == nil {
		return s.Ours, false, nil
	}
	base := s.Base
	if base == nil {
		base = &gitFile{}
	}
	for _, file := range []*gitFile{base, s.Ours, s.Theirs} {
		if bytes.IndexByte(file.Content, 0) >= 0 {
			return s.Ours, true, nil
		}
	}
	dir, err := os.MkdirTemp("", "tod-merge-*")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(dir)
	args := []string{"merge-file", "-p", "-L", "ours", "-L", "base", "-L", "theirs"}
	for name, file := range map[string]*gitFile{"base": base, "ours": s.Ours, "theirs": s.Theirs} {
		if err := os.WriteFile(filepath.Join(dir, name), file.Content, 0600); err != nil {
			return nil, false, err
		}
	}
	cmd := exec.Command("git", append(args, "ours", "base", "theirs")...)
	cmd.Dir = dir
	data, err := cmd.Output()
	var exit *exec.ExitError
	// merge-file returns the number of conflicts (capped at 127).
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() < 1 || exit.ExitCode() > 127) {
		return nil, false, fmt.Errorf("git merge-file failed: %w", err)
	}
	return &gitFile{Mode: s.Ours.Mode, Content: data}, false, nil
}

func writeResolutionFile(path string, file *gitFile) error {
	if file == nil {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tod-edit-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(file.Content)
	err = errors.Join(err, tmp.Chmod(file.permissions()), tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (f *rebaseFlow) install(c *conflict) error {
	r := f.repo
	var index bytes.Buffer
	for _, name := range c.managed() {
		path, err := r.resolutionPath(name)
		if err != nil {
			return err
		}
		// Clear stage zero before installing a conflict, even for add/add.
		fmt.Fprintf(&index, "0 %040d\t%s%c", 0, name, 0)
		file := c.Changes[name]
		first, entries := 0, []*gitFile{file}
		if stages, ok := c.Files[name]; ok {
			first, entries = 1, []*gitFile{stages.Base, stages.Ours, stages.Theirs}
			var binary bool
			file, binary, err = stages.workingFile()
			if err != nil {
				return err
			}
			if binary {
				f.cmd.PrintErrf("Binary conflict in %s. Supply a replacement or run git checkout --ours -- %s or git checkout --theirs -- %s\n", name, shellArg(name), shellArg(name))
			}
		}
		for i, entry := range entries {
			if entry == nil {
				continue
			}
			hash, err := r.raw(bytes.NewReader(entry.Content), "hash-object", "-w", "--stdin")
			if err != nil {
				return err
			}
			fmt.Fprintf(&index, "%o %s %d\t%s%c", entry.Mode, bytes.TrimSpace(hash), first+i, name, 0)
		}
		if err := writeResolutionFile(path, file); err != nil {
			return err
		}
	}
	_, err := r.raw(&index, "update-index", "-z", "--index-info")
	return err
}

var markers = regexp.MustCompile(`(?m)^(<{7,}|={7,}|>{7,}|\|{7,})([ \t\r]|$)`)

func (r *stackRepo) readFile(name string, mode int) (*gitFile, error) {
	path, err := r.resolutionPath(name)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		mode = 0100644
		if info.Mode()&0111 != 0 {
			mode = 0100755
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &gitFile{Mode: mode, Content: data}, nil
}

func (r *stackRepo) readAnswer(c *conflict) (*answer, error) {
	a := &answer{Token: c.Token, Files: map[string]*gitFile{}}
	for name, s := range c.Files {
		side := s.Ours
		if side == nil {
			side = s.Theirs
		}
		file, err := r.readFile(name, side.Mode)
		if err != nil {
			return nil, err
		}
		if file != nil && bytes.IndexByte(file.Content, 0) < 0 && markers.Match(file.Content) {
			return nil, fmt.Errorf("conflict markers remain in %s", name)
		}
		a.Files[name] = file
	}
	return a, nil
}

// Changes outside the listed conflict paths belong to the user. Check both
// the index and worktree before submitting or removing a prepared resolution.
func (r *stackRepo) checkEdits(c *conflict, installed bool) error {
	status, err := r.raw(nil, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	for _, row := range strings.Split(string(status), "\x00") {
		if row == "" {
			continue
		}
		name := row[3:]
		_, editable := c.Files[name]
		_, clean := c.Changes[name]
		if !editable && !clean {
			return fmt.Errorf("unrelated change in %s. Save it separately first", name)
		}
	}
	for _, name := range c.managed() {
		if _, err := r.resolutionPath(name); err != nil {
			return err
		}
	}
	if !installed {
		return nil
	}
	for name, expected := range c.Changes {
		mode := 0
		if expected != nil {
			mode = expected.Mode
		}
		actual, err := r.readFile(name, mode)
		if err != nil {
			return err
		}
		if (actual == nil) != (expected == nil) || actual != nil && (actual.Mode != expected.Mode || !bytes.Equal(expected.Content, actual.Content)) {
			return fmt.Errorf("unrelated edits to %s. Save them separately first", name)
		}
		if _, err = r.git("--literal-pathspecs", "diff-files", "--quiet", "--", name); err != nil {
			return fmt.Errorf("unrelated index change at %s: %w", name, err)
		}
	}
	return nil
}

// A conflict can be absent from the target (add/add or modify/delete).
// Git restore refuses unmerged paths missing from its source, so explicitly
// remove just those entries from the index and working tree.
func (r *stackRepo) clearEdits(c *conflict) error {
	var restore, remove bytes.Buffer
	for _, name := range c.managed() {
		tracked, err := r.git("--literal-pathspecs", "ls-tree", "HEAD", "--", name)
		if err != nil {
			return err
		}
		if tracked != "" {
			restore.WriteString(name)
			restore.WriteByte(0)
		} else {
			path, err := r.resolutionPath(name)
			if err != nil {
				return err
			}
			if err := writeResolutionFile(path, nil); err != nil {
				return err
			}
			remove.WriteString(name)
			remove.WriteByte(0)
		}
	}
	if remove.Len() > 0 {
		if _, err := r.raw(&remove, "update-index", "--force-remove", "-z", "--stdin"); err != nil {
			return err
		}
	}
	if restore.Len() > 0 {
		_, err := r.raw(&restore, "--literal-pathspecs", "restore", "--source=HEAD", "--staged", "--worktree", "--pathspec-from-file=-", "--pathspec-file-nul")
		return err
	}
	return nil
}
