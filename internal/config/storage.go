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

var storageKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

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
	for key, root := range result {
		if !storageKey.MatchString(key) || !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
			return nil, errors.New("invalid local storage key or path")
		}
		root = filepath.Clean(root)
		if root == string(filepath.Separator) {
			return nil, errors.New("local storage requires a dedicated directory")
		}
		result[key] = root
		roots = append(roots, root+string(filepath.Separator))
	}
	slices.Sort(roots)
	for i := 1; i < len(roots); i++ {
		if strings.HasPrefix(roots[i], roots[i-1]) {
			return nil, errors.New("local storage paths must be distinct and non-overlapping")
		}
	}
	return result, nil
}
