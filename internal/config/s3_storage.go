package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var (
	s3Region = regexp.MustCompile(`^[a-z0-9-]+$`)
	envName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type S3Storage struct {
	Endpoint     string   `json:"endpoint"`
	Bucket       string   `json:"bucket"`
	Region       string   `json:"region"`
	AccessKeyEnv string   `json:"access_key_env"`
	SecretKeyEnv string   `json:"secret_key_env"`
	URL          *url.URL `json:"-"`
	AccessKey    string   `json:"-"`
	SecretKey    string   `json:"-"`
}

func LoadS3Storages() (map[string]S3Storage, error) {
	result := make(map[string]S3Storage)
	raw := os.Getenv("SYNAPSE_S3_STORAGES")
	if raw == "" {
		return result, nil
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result == nil {
		return nil, errors.New("SYNAPSE_S3_STORAGES must map backend keys to S3 configurations")
	}
	buckets := make(map[string]bool, len(result))
	for key, cfg := range result {
		if !storageKey.MatchString(key) {
			return nil, errors.New("invalid S3 backend key")
		}
		endpoint, err := url.Parse(cfg.Endpoint)
		if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
			(endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
			(endpoint.EscapedPath() != "" && endpoint.EscapedPath() != "/") || endpoint.ForceQuery ||
			endpoint.RawQuery != "" || strings.Contains(cfg.Endpoint, "#") {
			return nil, fmt.Errorf("S3 backend %q requires an HTTP(S) endpoint without credentials, path or query", key)
		}
		if cfg.Region == "" {
			cfg.Region = "us-east-1"
		}
		if cfg.Bucket == "" || !s3Region.MatchString(cfg.Region) ||
			!envName.MatchString(cfg.AccessKeyEnv) || !envName.MatchString(cfg.SecretKeyEnv) {
			return nil, fmt.Errorf("S3 backend %q requires bucket, valid region and credential variable names", key)
		}
		cfg.AccessKey, cfg.SecretKey = os.Getenv(cfg.AccessKeyEnv), os.Getenv(cfg.SecretKeyEnv)
		if cfg.AccessKey == "" || cfg.SecretKey == "" {
			return nil, fmt.Errorf("S3 backend %q requires credentials from its configured environment variables", key)
		}
		host := strings.TrimSuffix(strings.ToLower(endpoint.Hostname()), ".")
		port := endpoint.Port()
		if (endpoint.Scheme == "https" && port == "443") || (endpoint.Scheme == "http" && port == "80") {
			port = ""
		}
		bucketKey := net.JoinHostPort(host, port) + "/" + cfg.Bucket
		if buckets[bucketKey] {
			return nil, fmt.Errorf("S3 backend %q reuses a configured bucket", key)
		}
		buckets[bucketKey] = true
		cfg.URL = endpoint
		result[key] = cfg
	}
	return result, nil
}
