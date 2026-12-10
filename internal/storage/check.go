package storage

import (
	"context"
	"io/fs"
	"os"
	"strings"
)

type Finding struct {
	Kind string
	Key  string
}

// Check scans only names owned by the local adapter. Stop all writers before
// calling it, particularly when removing unreferenced objects.
func (s *Local) Check(ctx context.Context, keys []string, apply bool, report func(Finding)) error {
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	expected := make(map[string]bool, len(keys))
	for _, key := range keys {
		expected[key] = true
	}
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if name != "." && !projectKey.MatchString(name) {
				return fs.SkipDir
			}
			return nil
		}
		object := strings.TrimSuffix(name, ".part")
		if !objectKey.MatchString(object) || !entry.Type().IsRegular() {
			return nil
		}
		if expected[name] {
			delete(expected, name)
			return nil
		}
		kind := "unreferenced"
		if object != name {
			kind = "staged"
		}
		report(Finding{Kind: kind, Key: name})
		if apply {
			return root.Remove(name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, key := range keys {
		if expected[key] {
			report(Finding{Kind: "missing", Key: key})
		}
	}
	return nil
}
