// Package blobtest gives tests a real S3-compatible service (Versity S3 Gateway through
// testcontainers-go, Docker or Podman): one container and one bucket per test binary, one fresh
// key prefix per test, so tests stay independent and parallel. Test support only — never imported
// by production code.
package blobtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"zara/api/internal/framework/blobs"
)

// Image is the S3 gateway image of the Compose stacks (infra/local/docker-compose.yaml).
const Image = "docker.io/versity/versitygw:v1.11.0"

const (
	// Bucket is the test binary's bucket.
	Bucket    = "zara-test"
	accessKey = "test-access"
	// nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret -- a fixed test value for a throwaway container, not a credential of any system
	secretKey = "test-secret-not-a-credential"
	region    = "us-east-1"
)

// Server is one running gateway with its bucket.
type Server struct {
	Container testcontainers.Container
	Endpoint  string
	Client    *s3.Client
}

var (
	once     sync.Once
	shared   *Server
	startErr error
)

// Start runs a new gateway and creates the bucket. Most tests share one (Shared); a test that
// stops the service starts its own.
func Start(ctx context.Context) (*Server, error) {
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        Image,
			ExposedPorts: []string{"7070/tcp"},
			Env:          map[string]string{"ROOT_ACCESS_KEY_ID": accessKey, "ROOT_SECRET_ACCESS_KEY": secretKey},
			Entrypoint:   []string{"sh", "-c", "mkdir -p /data/gw && exec versitygw --quiet posix /data/gw"},
			WaitingFor:   wait.ForListeningPort("7070/tcp").WithStartupTimeout(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		return nil, err
	}
	endpoint, err := container.PortEndpoint(ctx, "7070/tcp", "http")
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}
	server := &Server{Container: container, Endpoint: endpoint, Client: newClient(endpoint)}
	for attempt := 0; ; attempt++ {
		_, err = server.Client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(Bucket)})
		if err == nil || attempt >= 20 {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, fmt.Errorf("create test bucket: %w", err)
	}
	return server, nil
}

func newClient(endpoint string) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint:               aws.String(endpoint),
		Region:                     region,
		Credentials:                credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		UsePathStyle:               true,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
}

// Shared returns the test binary's gateway, starting it on first use.
func Shared(t testing.TB) *Server {
	t.Helper()
	once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		shared, startErr = Start(ctx)
	})
	require.NoError(t, startErr, "start the S3 gateway with testcontainers (is Docker or a Podman machine running?)")
	return shared
}

// Terminate stops the shared gateway; call it from TestMain after the tests ran.
func Terminate() {
	if shared != nil {
		_ = shared.Container.Terminate(context.Background())
	}
}

// Store is a chunk store on the shared gateway under a fresh prefix of its own.
type Store struct {
	*blobs.S3Store
	Prefix string
	server *Server
}

// NewStore returns a store with a random prefix on the shared gateway.
func NewStore(t testing.TB) *Store {
	t.Helper()
	return NewStoreOn(t, Shared(t))
}

// NewStoreOn returns a store with a random prefix on server.
func NewStoreOn(t testing.TB, server *Server) *Store {
	t.Helper()
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	prefix := "t_" + hex.EncodeToString(suffix) + "/"
	store, err := blobs.NewS3Store(context.Background(), blobs.S3Options{
		Endpoint: server.Endpoint, Region: region, Bucket: Bucket, Prefix: prefix,
		AccessKeyID: accessKey, SecretAccessKey: secretKey, ForcePathStyle: true,
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	require.NoError(t, err)
	return &Store{S3Store: store, Prefix: prefix, server: server}
}

// Keys lists every key of the store under rest (relative to its prefix), sorted, without the
// prefix — e.g. Keys(t, "chunks/") gives "chunks/<vault>/<item>/<index>".
func (s *Store) Keys(t testing.TB, rest string) []string {
	t.Helper()
	var keys []string
	pages := s3.NewListObjectsV2Paginator(s.server.Client, &s3.ListObjectsV2Input{Bucket: aws.String(Bucket), Prefix: aws.String(s.Prefix + rest)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.Background())
		require.NoError(t, err)
		for _, obj := range page.Contents {
			keys = append(keys, strings.TrimPrefix(aws.ToString(obj.Key), s.Prefix))
		}
	}
	sort.Strings(keys)
	return keys
}

// Put writes an object at rest (relative to the store's prefix), bypassing the store.
func (s *Store) Put(t testing.TB, rest string, body []byte) {
	t.Helper()
	_, err := s.server.Client.PutObject(context.Background(), &s3.PutObjectInput{
		Bucket: aws.String(Bucket), Key: aws.String(s.Prefix + rest), Body: bytes.NewReader(body),
	})
	require.NoError(t, err)
}

// Get reads the object at rest (relative to the store's prefix), bypassing the store.
func (s *Store) Get(t testing.TB, rest string) []byte {
	t.Helper()
	out, err := s.server.Client.GetObject(context.Background(), &s3.GetObjectInput{Bucket: aws.String(Bucket), Key: aws.String(s.Prefix + rest)})
	require.NoError(t, err)
	defer func() { _ = out.Body.Close() }()
	body, err := io.ReadAll(out.Body)
	require.NoError(t, err)
	return body
}

// ChunkKey is the key of a committed chunk, relative to the store's prefix.
func ChunkKey(vaultID, itemID string, index int) string {
	return fmt.Sprintf("chunks/%s/%s/%d", vaultID, itemID, index)
}
