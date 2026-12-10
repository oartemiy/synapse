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

// Check scans only names owned by the local adapter. Stop writers before
// removing unreferenced objects.
func (s *Local) Check(ctx context.Context, keys []string, apply bool, report func(Finding)) error {
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	scan := func(observe func(Finding)) error {
		return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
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
			if objectKey.MatchString(object) && entry.Type().IsRegular() {
				kind := "unreferenced"
				if object != name {
					kind = "staged"
				}
				observe(Finding{Kind: kind, Key: name})
			}
			return nil
		})
	}
	return reconcile(ctx, keys, apply, report, scan, root.Remove)
}

// Inventory must succeed before cleanup starts. Report the complete discrepancy
// list first so an interrupted or failed inventory never deletes any objects.
func reconcile(ctx context.Context, keys []string, apply bool, report func(Finding), scan func(func(Finding)) error, remove func(string) error) error {
	expected := make(map[string]bool, len(keys))
	for _, key := range keys {
		expected[key] = true
	}
	var removals []string
	if err := scan(func(finding Finding) {
		if expected[finding.Key] {
			delete(expected, finding.Key)
			return
		}
		report(finding)
		if apply {
			removals = append(removals, finding.Key)
		}
	}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, key := range keys {
		if expected[key] {
			report(Finding{Kind: "missing", Key: key})
		}
	}
	for _, key := range removals {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := remove(key); err != nil {
			return err
		}
	}
	return ctx.Err()
}
