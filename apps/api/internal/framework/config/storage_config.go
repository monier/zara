package config

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// prefixPattern accepts an empty prefix or one or more path segments of safe characters, each
// followed by "/": no leading "/", no "." or ".." segment, nothing that could reach another
// instance's keys.
var prefixPattern = regexp.MustCompile(`^([A-Za-z0-9_-][A-Za-z0-9._-]*/)*$`)

// bucketPattern is the S3 bucket naming rule (3–63 lower-case letters, digits, dots and hyphens,
// starting and ending with a letter or digit).
var bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// StorageConfig is where file chunk ciphertext lives: one private bucket of an S3-compatible
// service, shared by every instance (temp/s3-storage/plan.md section 4). The API never creates
// the bucket; an operator does.
type StorageConfig struct {
	// Endpoint is the service's base URL (S3_ENDPOINT), e.g. https://s3.eu-west-3.amazonaws.com.
	Endpoint string
	// Region is the signing region (S3_REGION).
	Region string
	// Bucket is the existing private bucket (S3_BUCKET).
	Bucket string
	// Prefix is prepended to every key (S3_PREFIX, empty or ending in "/"), so several instances
	// with their own schema can share one bucket.
	Prefix string
	// AccessKeyID and SecretAccessKey are the static credentials (S3_ACCESS_KEY_ID,
	// S3_SECRET_ACCESS_KEY). Never logged.
	AccessKeyID     string
	SecretAccessKey string
	// ForcePathStyle addresses the bucket in the path rather than the host name
	// (S3_FORCE_PATH_STYLE=true), as most self-hosted services require.
	ForcePathStyle bool
	// AllowHTTP (ZARA_DEV_S3_HTTP=enabled) accepts a plain http endpoint — the local S3 gateway of
	// the infra/local Compose files only. Production requires https.
	AllowHTTP bool
}

// String never prints the credentials.
func (c StorageConfig) String() string {
	return fmt.Sprintf("s3 endpoint=%s bucket=%s prefix=%q", c.Endpoint, c.Bucket, c.Prefix)
}

func loadStorage(ctx context.Context, get func(key, fallback string) string, secrets SecretProvider) (StorageConfig, error) {
	allowHTTP := false
	switch get("ZARA_DEV_S3_HTTP", "") {
	case "":
	case "enabled":
		allowHTTP = true
	default:
		return StorageConfig{}, fmt.Errorf("ZARA_DEV_S3_HTTP must be empty or \"enabled\"")
	}

	endpoint := strings.TrimRight(get("S3_ENDPOINT", ""), "/")
	if endpoint == "" {
		return StorageConfig{}, fmt.Errorf("S3_ENDPOINT is required (the S3-compatible service holding file chunks)")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return StorageConfig{}, fmt.Errorf("S3_ENDPOINT %q must be a base URL such as https://s3.example.com", endpoint)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && allowHTTP:
	case u.Scheme == "http":
		return StorageConfig{}, fmt.Errorf("S3_ENDPOINT must use https (plain http is accepted only with ZARA_DEV_S3_HTTP=enabled, for local development)")
	default:
		return StorageConfig{}, fmt.Errorf("S3_ENDPOINT %q must be an http(s) URL", endpoint)
	}

	region := get("S3_REGION", "")
	if region == "" {
		return StorageConfig{}, fmt.Errorf("S3_REGION is required (us-east-1 for most self-hosted services)")
	}
	bucket := get("S3_BUCKET", "")
	if !bucketPattern.MatchString(bucket) {
		return StorageConfig{}, fmt.Errorf("S3_BUCKET %q is not a valid bucket name", bucket)
	}
	prefix := get("S3_PREFIX", "")
	if !prefixPattern.MatchString(prefix) {
		return StorageConfig{}, fmt.Errorf("S3_PREFIX %q must be empty or segments ending in \"/\" (no leading \"/\", no \".\" or \"..\")", prefix)
	}
	for _, segment := range strings.Split(strings.TrimSuffix(prefix, "/"), "/") {
		if segment == "." || segment == ".." {
			return StorageConfig{}, fmt.Errorf("S3_PREFIX %q must not contain \".\" or \"..\" segments", prefix)
		}
	}

	accessKey, err := secrets.Get(ctx, S3AccessKeyID)
	if err != nil {
		return StorageConfig{}, err
	}
	secretKey, err := secrets.Get(ctx, S3SecretAccessKey)
	if err != nil {
		return StorageConfig{}, err
	}

	forcePathStyle := false
	switch strings.ToLower(get("S3_FORCE_PATH_STYLE", "false")) {
	case "false":
	case "true":
		forcePathStyle = true
	default:
		return StorageConfig{}, fmt.Errorf("S3_FORCE_PATH_STYLE must be true or false")
	}

	return StorageConfig{
		Endpoint:        u.Scheme + "://" + u.Host,
		Region:          region,
		Bucket:          bucket,
		Prefix:          prefix,
		AccessKeyID:     accessKey,
		SecretAccessKey: secretKey,
		ForcePathStyle:  forcePathStyle,
		AllowHTTP:       allowHTTP,
	}, nil
}
