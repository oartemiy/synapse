package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadLocalStoragesRejectsPhysicalOverlap(t *testing.T) {
	dir := t.TempDir()
	volume := filepath.Join(dir, "storage")
	if err := os.Mkdir(volume, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(volume, alias); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{alias, filepath.Join(alias, "offline")} {
		encoded, err := json.Marshal(map[string]string{"archive": volume, "online": other})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("SYNAPSE_LOCAL_STORAGES", string(encoded))
		if _, err := LoadLocalStorages(); !errors.Is(err, errOverlappingStorageRoots) {
			t.Fatalf("accepted overlapping local paths: %v", err)
		}
	}
}

func TestLoadS3StoragesRejectsDefaultPortAlias(t *testing.T) {
	t.Setenv("S3_TEST_ACCESS", "test-access")
	t.Setenv("S3_TEST_SECRET", "test-secret")
	t.Setenv("SYNAPSE_S3_STORAGES", `{
		"archive": {"endpoint":"https://objects.example.test", "bucket":"synapse-artifacts",
			"access_key_env":"S3_TEST_ACCESS", "secret_key_env":"S3_TEST_SECRET"},
		"online": {"endpoint":"https://OBJECTS.example.test.:443", "bucket":"synapse-artifacts",
			"access_key_env":"S3_TEST_ACCESS", "secret_key_env":"S3_TEST_SECRET"}
	}`)
	if _, err := LoadS3Storages(); err == nil {
		t.Fatal("accepted two storage keys for the same S3 bucket")
	}
}
