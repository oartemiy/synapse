package projects

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	compactID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	lineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")
)

func pageSize(value string, fallback, maximum int32) (int32, error) {
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(value, 10, 32)
	if err != nil || n < 1 || n > int64(maximum) {
		return 0, ErrInvalid
	}
	return int32(n), nil
}

func artifactPageSize(value string) (int32, error) {
	count, err := pageSize(value, 50, 100)
	if err != nil {
		return 0, ErrInvalidArtifact
	}
	return count, nil
}
