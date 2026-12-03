package config

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_ReadsTheChunkStorage(t *testing.T) {
	env := validEnv()
	env["S3_ENDPOINT"] = "https://s3.example.com/"
	env["S3_PREFIX"] = "zara/race/"
	env["S3_FORCE_PATH_STYLE"] = "true"
	cfg, err := Load(context.Background(), lookupFrom(env))

	require.NoError(t, err)
	assert.Equal(t, StorageConfig{
		Endpoint: "https://s3.example.com", Region: "us-east-1", Bucket: "zara-chunks", Prefix: "zara/race/",
		AccessKeyID: "test-access", SecretAccessKey: storageSecret, ForcePathStyle: true,
	}, cfg.Storage)
}

func TestLoad_RefusesToStartWithoutChunkStorage(t *testing.T) {
	for _, key := range []string{"S3_ENDPOINT", "S3_REGION", "S3_BUCKET", "S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY"} {
		env := validEnv()
		delete(env, key)
		_, err := Load(context.Background(), lookupFrom(env))
		require.ErrorIs(t, err, ErrInvalidConfig, key)
		assert.Contains(t, err.Error(), key)
	}
}

func TestLoad_RefusesMalformedChunkStorage(t *testing.T) {
	cases := map[string]string{
		"S3_ENDPOINT":         "ftp://s3.example.com",
		"S3_BUCKET":           "Not_A_Bucket",
		"S3_FORCE_PATH_STYLE": "yes",
		"ZARA_DEV_S3_HTTP":    "true",
	}
	for _, bad := range []string{"/abs/", "no-slash", "../up/", "a/../b/", "./x/", "a//b/"} {
		cases["S3_PREFIX="+bad] = bad
	}
	for name, value := range cases {
		env := validEnv()
		key := name
		if i := len("S3_PREFIX="); len(name) > i && name[:i] == "S3_PREFIX=" {
			key = "S3_PREFIX"
		}
		env[key] = value
		_, err := Load(context.Background(), lookupFrom(env))
		assert.ErrorIs(t, err, ErrInvalidConfig, name)
	}
}

// Plain http reaches the storage only with the dev switch (the local gateway); production
// requires https.
func TestLoad_RefusesAPlainHTTPStorageUnlessTheDevSwitchIsOn(t *testing.T) {
	env := validEnv()
	env["S3_ENDPOINT"] = "http://s3:7070"
	_, err := Load(context.Background(), lookupFrom(env))
	require.ErrorIs(t, err, ErrInvalidConfig)
	assert.Contains(t, err.Error(), "https")

	env["ZARA_DEV_S3_HTTP"] = "enabled"
	cfg, err := Load(context.Background(), lookupFrom(env))
	require.NoError(t, err)
	assert.Equal(t, "http://s3:7070", cfg.Storage.Endpoint)
	assert.True(t, cfg.Storage.AllowHTTP)
}

func TestStorageConfig_NeverPrintsItsCredentials(t *testing.T) {
	cfg, err := Load(context.Background(), lookupFrom(validEnv()))
	require.NoError(t, err)
	for _, printed := range []string{cfg.Storage.String(), fmt.Sprint(cfg.Storage), fmt.Sprintf("%v", cfg.Storage)} {
		assert.NotContains(t, printed, storageSecret)
		assert.NotContains(t, printed, "test-access")
	}
}
