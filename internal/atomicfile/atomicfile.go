// Package atomicfile writes a file in one step: a temporary file beside the
// target, then a rename over it.
//
// A rename within one directory is atomic, so a reader sees either the old
// file or the new one and never a half-written mixture — the failure mode of
// os.WriteFile when a process dies mid-write or a crash truncates the file.
// Two details are the whole reason this is a package rather than four lines
// copied where they are needed:
//
//   - The temporary file inherits the permissions of the file it replaces.
//     os.CreateTemp makes a 0600 file, and a rename installs that mode on the
//     destination: saving an executable script or a 0644 document through a
//     plain temp-file writer silently strips its permissions.
//   - A write that fails leaves nothing behind. The temporary is removed on
//     every error path, because a stray .dmcode-* file in the tree is a file
//     the agent, the watcher and `git status` all get to see.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write replaces path with data.
//
// An existing file keeps its permission bits; a new file gets 0644, the mode
// the editor and the tools have always created files with. The parent
// directory is not created — a save into a directory that does not exist is
// an error the caller should hear about, not a directory it did not ask for.
func Write(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".dmcode-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}

	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
