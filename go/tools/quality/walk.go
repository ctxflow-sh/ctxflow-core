package main

import (
	"io/fs"
	"strings"
)

// walkFiles calls visit for every file under fsys. A directory is skipped when its name starts with a dot or skip
// reports it (skip gets the entry and its path).
func walkFiles(fsys fs.FS, skip func(d fs.DirEntry, name string) bool, visit func(name string) error) error {
	return fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (strings.HasPrefix(d.Name(), ".") || skip(d, name)) {
				return fs.SkipDir
			}
			return nil
		}
		return visit(name)
	})
}
