package tools

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// WorkspaceFiles lists the files a `@` mention can name, relative to the
// workspace root, forward-slashed and sorted.
//
// It lives here rather than in the TUI because the set of files a mention may
// name has to be the set the tools may read: a picker built from its own walk
// would offer paths the boundary refuses, and the two walks would disagree about
// which directories are worth showing — a second answer to a question that
// already has one, `isIgnoredDir`. The walk is therefore the same one glob and
// list_dir make.
//
// limit bounds the walk, and the caller chooses it: a completion list is drawn
// from what this returns, and a monorepo with two hundred thousand files must
// not become two hundred thousand rows. The truncation is silent because the
// list is rewritten on every keystroke — the user's next letter asks again.
func WorkspaceFiles(limit int) ([]string, error) {
	root, err := resolve("")
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	prefix := filepath.ToSlash(root) + "/"
	files := make([]string, 0, 256)
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// An unreadable directory is not a reason to lose the list: the
			// completion is a convenience, and the file it cannot see is one the
			// user can still type by hand.
			return nil
		}
		if d.IsDir() {
			if path != root && isIgnoredDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		// A symlink is listed rather than followed: resolve refuses a link that
		// leaves the tree, and offering one here would be offering a path the
		// tool then rejects.
		if !d.Type().IsRegular() {
			return nil
		}
		if len(files) >= limit {
			return filepath.SkipAll
		}
		files = append(files, strings.TrimPrefix(filepath.ToSlash(path), prefix))
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Strings(files)
	return files, nil
}
