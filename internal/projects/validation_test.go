package projects

import (
	"errors"
	"testing"
)

func TestPageSize(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int32
	}{{"", 20}, {"1", 1}, {"50", 50}, {"51", 0}, {"0", 0}, {"-1", 0}, {"2147483648", 0}, {"1.5", 0}, {" 3", 0}} {
		got, err := pageSize(tc.raw, 20, 50)
		if got != tc.want || (tc.want == 0 && !errors.Is(err, ErrInvalid)) || (tc.want > 0 && err != nil) {
			t.Errorf("pageSize(%q) = %d, %v", tc.raw, got, err)
		}
	}
	if _, err := artifactPageSize("101"); !errors.Is(err, ErrInvalidArtifact) {
		t.Errorf("artifact pagination error = %v", err)
	}
}
