package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	storageKey                 = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	errOverlappingStorageRoots = errors.New("local storage paths must be distinct and non-overlapping")
)

// LoadLocalStorages maps stable backend keys to manually provisioned private volumes.
func LoadLocalStorages() (map[string]string, error) {
	result := make(map[string]string)
	raw := os.Getenv("SYNAPSE_LOCAL_STORAGES")
	if raw == "" {
		return result, nil
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result == nil {
		return nil, errors.New("SYNAPSE_LOCAL_STORAGES must map backend keys to absolute directory paths")
	}
	roots := make([]string, 0, len(result))
	resolvedRoots := make([]string, 0, len(result))
	directories := make([]os.FileInfo, 0, len(result))
	for key, root := range result {
		if !storageKey.MatchString(key) || !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
			return nil, errors.New("invalid local storage key or path")
		}
		root = filepath.Clean(root)
		resolved := resolveStorageRoot(root)
		if resolved == string(filepath.Separator) {
			return nil, errors.New("local storage requires a dedicated directory")
		}
		result[key] = root
		roots = append(roots, root+string(filepath.Separator))
		resolvedRoots = append(resolvedRoots, resolved+string(filepath.Separator))
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			if slices.ContainsFunc(directories, func(other os.FileInfo) bool { return os.SameFile(info, other) }) {
				return nil, errOverlappingStorageRoots
			}
			directories = append(directories, info)
		}
	}
	if overlappingRoots(roots) || overlappingRoots(resolvedRoots) {
		return nil, errOverlappingStorageRoots
	}
	return result, nil
}

func overlappingRoots(roots []string) bool {
	slices.Sort(roots)
	for i := 1; i < len(roots); i++ {
		if strings.HasPrefix(roots[i], roots[i-1]) {
			return true
		}
	}
	return false
}

// Resolve existing ancestors even when a volume has yet to be mounted. Keep
// accepting unavailable roots because their I/O errors belong to the adapter.
func resolveStorageRoot(root string) string {
	resolved, err := filepath.EvalSymlinks(root)
	if err == nil {
		return resolved
	}
	parent := filepath.Dir(root)
	if parent == root || !errors.Is(err, os.ErrNotExist) {
		return root
	}
	return filepath.Join(resolveStorageRoot(parent), filepath.Base(root))
}
