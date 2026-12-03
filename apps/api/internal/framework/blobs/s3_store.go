package blobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// idPattern accepts only canonical lower-case UUIDs: no "/", no "..", nothing a caller could use
// to reach a key outside its own vault and item.
var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

const (
	chunksRoot  = "chunks/"
	stagingRoot = "staging/"
	// deleteBatch is the most keys one DeleteObjects call takes.
	deleteBatch = 1000
	// metadataTimeout bounds every call that moves no chunk body (head, list, copy, delete).
	metadataTimeout = 15 * time.Second
	// startupTimeout is how long NewS3Store waits for the bucket at start.
	startupTimeout = 30 * time.Second
)

// S3Options configures S3Store. The credentials are never logged.
type S3Options struct {
	Endpoint        string
	Region          string
	Bucket          string
	Prefix          string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
}

// S3Store is the Store on one bucket of an S3-compatible service. Layout
// (temp/s3-storage/plan.md section 2):
//
//	<prefix>chunks/<vault>/<item>/<index>            committed chunk
//	<prefix>staging/<vault>/<item>/<index>-<random>  chunk being received
type S3Store struct {
	client *s3.Client
	bucket string
	prefix string
}

// NewS3Store returns a store on the bucket and checks, for up to 30 s, that the bucket answers and
// accepts a write: an instance that cannot store chunks refuses to start rather than take uploads
// it cannot keep. The API never creates the bucket.
func NewS3Store(ctx context.Context, opts S3Options, logger *slog.Logger) (*S3Store, error) {
	if opts.Bucket == "" || opts.Endpoint == "" {
		return nil, errors.New("chunk storage: endpoint and bucket are required")
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   100,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String(opts.Endpoint),
		Region:       opts.Region,
		Credentials:  credentials.NewStaticCredentialsProvider(opts.AccessKeyID, opts.SecretAccessKey, ""),
		UsePathStyle: opts.ForcePathStyle,
		// No overall client timeout: a chunk body streams for as long as the browser takes. Calls
		// without a body get their own deadline (metadataTimeout).
		HTTPClient: &http.Client{Transport: transport},
		// Checksums only where the S3 API requires them: several S3-compatible services refuse
		// the SDK's default request checksums.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		RetryMaxAttempts:           3,
	})
	store := &S3Store{client: client, bucket: opts.Bucket, prefix: opts.Prefix}

	deadline := time.Now().Add(startupTimeout)
	for {
		err := store.probeWrite(ctx)
		if err == nil {
			return store, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return nil, fmt.Errorf("chunk storage: bucket %q is not usable: %w", opts.Bucket, err)
		}
		logger.Warn("chunk storage not ready yet; retrying", slog.String("bucket", opts.Bucket), slog.String("error", err.Error()))
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// probeWrite checks that the bucket answers and that an object can be written and removed.
func (s *S3Store) probeWrite(ctx context.Context) error {
	if err := s.Check(ctx); err != nil {
		return err
	}
	key := s.prefix + stagingRoot + "probe-" + randomSuffix()
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key), Body: strings.NewReader(""), ContentLength: aws.Int64(0),
	}); err != nil {
		return fmt.Errorf("write probe: %w", err)
	}
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)}); err != nil {
		return fmt.Errorf("delete probe: %w", err)
	}
	return nil
}

// Name implements the readiness probe (services.DependencyProbe).
func (s *S3Store) Name() string { return "s3" }

// Check implements the readiness probe: the bucket answers within 2 s.
func (s *S3Store) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)}); err != nil {
		return unavailable("head bucket", err)
	}
	return nil
}

func validIDs(ids ...string) bool {
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			return false
		}
	}
	return true
}

func (s *S3Store) vaultPrefix(vaultID string) string { return s.prefix + chunksRoot + vaultID + "/" }

func (s *S3Store) itemPrefix(vaultID, itemID string) string {
	return s.vaultPrefix(vaultID) + itemID + "/"
}

func (s *S3Store) chunkKey(vaultID, itemID string, index int) string {
	return s.itemPrefix(vaultID, itemID) + strconv.Itoa(index)
}

// Stage implements Store. The body is streamed (never read whole into memory) with its exact
// length; one extra byte read afterwards tells a longer body. The PUT is sent once: a streamed
// body cannot be replayed, and the browser resends a failed chunk.
func (s *S3Store) Stage(ctx context.Context, vaultID, itemID string, index int, r io.Reader, size int64) (Staged, error) {
	if !validIDs(vaultID, itemID) || index < 0 {
		return nil, errors.New("invalid blob id")
	}
	if size < 0 {
		return nil, ErrSizeMismatch
	}
	staging := s.prefix + stagingRoot + vaultID + "/" + itemID + "/" + strconv.Itoa(index) + "-" + randomSuffix()
	body := &countingReader{r: r}
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(staging),
		Body:          io.LimitReader(body, size),
		ContentLength: aws.Int64(size),
		ContentType:   aws.String("application/octet-stream"),
	}, func(o *s3.Options) {
		o.RetryMaxAttempts = 1
		// The body is not seekable, so it cannot be hashed before sending: sign it as an
		// unsigned payload (its integrity rests on TLS, the exact length and the browser's
		// AES-GCM tag).
		o.APIOptions = append(o.APIOptions, v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)
	})
	if body.err != nil && !errors.Is(body.err, io.EOF) {
		// The browser's body failed (disconnect, or more than the request cap): nothing stored
		// survives a failed PUT, and a successful one is removed.
		s.deleteQuietly(staging)
		return nil, fmt.Errorf("read chunk body: %w", body.err)
	}
	// Short only when the browser's body really ended early (EOF before size): a PUT that failed
	// before reading the body is the storage's failure, not the browser's.
	short := body.n < size && errors.Is(body.err, io.EOF)
	if short || (err == nil && body.n < size) {
		s.deleteQuietly(staging)
		return nil, ErrSizeMismatch
	}
	if err != nil {
		s.deleteQuietly(staging)
		return nil, unavailable("put chunk", err)
	}
	var extra [1]byte
	if n, _ := r.Read(extra[:]); n > 0 {
		s.deleteQuietly(staging)
		return nil, ErrSizeMismatch
	}
	return &s3Staged{store: s, staging: staging, final: s.chunkKey(vaultID, itemID, index)}, nil
}

// Open implements Store. The body streams for as long as the caller reads it, under ctx.
func (s *S3Store) Open(ctx context.Context, vaultID, itemID string, index int) (io.ReadCloser, int64, error) {
	if !validIDs(vaultID, itemID) || index < 0 {
		return nil, 0, ErrNotFound
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(s.chunkKey(vaultID, itemID, index))})
	if isNotFound(err) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, unavailable("get chunk", err)
	}
	return out.Body, aws.ToInt64(out.ContentLength), nil
}

// Sizes implements Store.
func (s *S3Store) Sizes(ctx context.Context, vaultID, itemID string) (map[int]int64, error) {
	if !validIDs(vaultID, itemID) {
		return nil, errors.New("invalid blob id")
	}
	prefix := s.itemPrefix(vaultID, itemID)
	out := map[int]int64{}
	err := s.list(ctx, prefix, "", func(obj types.Object, _ string) {
		index, err := strconv.Atoi(strings.TrimPrefix(aws.ToString(obj.Key), prefix))
		if err == nil && index >= 0 {
			out[index] = aws.ToInt64(obj.Size)
		}
	})
	return out, err
}

// DeleteItem implements Store.
func (s *S3Store) DeleteItem(ctx context.Context, vaultID, itemID string) error {
	if !validIDs(vaultID, itemID) {
		return errors.New("invalid blob id")
	}
	return s.deletePrefix(ctx, s.itemPrefix(vaultID, itemID))
}

// DeleteVault implements Store.
func (s *S3Store) DeleteVault(ctx context.Context, vaultID string) error {
	if !validIDs(vaultID) {
		return errors.New("invalid blob id")
	}
	return s.deletePrefix(ctx, s.vaultPrefix(vaultID))
}

// Vaults implements Store.
func (s *S3Store) Vaults(ctx context.Context) ([]string, error) {
	return s.children(ctx, s.prefix+chunksRoot)
}

// Items implements Store.
func (s *S3Store) Items(ctx context.Context, vaultID string) ([]string, error) {
	if !validIDs(vaultID) {
		return nil, errors.New("invalid blob id")
	}
	return s.children(ctx, s.vaultPrefix(vaultID))
}

// SweepStaging implements Store. A staging object in use is younger than olderThan: a chunk
// upload never takes a day.
func (s *S3Store) SweepStaging(ctx context.Context, olderThan time.Duration) (int, error) {
	cutoff := time.Now().Add(-olderThan)
	var stale []string
	err := s.list(ctx, s.prefix+stagingRoot, "", func(obj types.Object, _ string) {
		if obj.LastModified != nil && obj.LastModified.Before(cutoff) {
			stale = append(stale, aws.ToString(obj.Key))
		}
	})
	if err != nil {
		return 0, err
	}
	return s.deleteKeys(ctx, stale)
}

// children lists the UUID-named "folders" directly under prefix.
func (s *S3Store) children(ctx context.Context, prefix string) ([]string, error) {
	var out []string
	err := s.list(ctx, prefix, "/", func(_ types.Object, common string) {
		name := strings.TrimSuffix(strings.TrimPrefix(common, prefix), "/")
		if idPattern.MatchString(name) {
			out = append(out, name)
		}
	})
	return out, err
}

// list pages through ListObjectsV2, calling visit for every object (and, with a delimiter, every
// common prefix as the second argument).
func (s *S3Store) list(ctx context.Context, prefix, delimiter string, visit func(types.Object, string)) error {
	input := &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Prefix: aws.String(prefix)}
	if delimiter != "" {
		input.Delimiter = aws.String(delimiter)
	}
	pages := s3.NewListObjectsV2Paginator(s.client, input)
	for pages.HasMorePages() {
		pageCtx, cancel := context.WithTimeout(ctx, metadataTimeout)
		page, err := pages.NextPage(pageCtx)
		cancel()
		if err != nil {
			return unavailable("list chunks", err)
		}
		for _, obj := range page.Contents {
			visit(obj, "")
		}
		for _, common := range page.CommonPrefixes {
			visit(types.Object{}, aws.ToString(common.Prefix))
		}
	}
	return nil
}

func (s *S3Store) deletePrefix(ctx context.Context, prefix string) error {
	var keys []string
	if err := s.list(ctx, prefix, "", func(obj types.Object, _ string) { keys = append(keys, aws.ToString(obj.Key)) }); err != nil {
		return err
	}
	_, err := s.deleteKeys(ctx, keys)
	return err
}

// deleteKeys removes keys in batches of deleteBatch and reports how many were removed. An absent
// key counts as removed (S3 reports it deleted).
func (s *S3Store) deleteKeys(ctx context.Context, keys []string) (int, error) {
	removed := 0
	for start := 0; start < len(keys); start += deleteBatch {
		batch := keys[start:min(start+deleteBatch, len(keys))]
		objects := make([]types.ObjectIdentifier, 0, len(batch))
		for _, key := range batch {
			objects = append(objects, types.ObjectIdentifier{Key: aws.String(key)})
		}
		callCtx, cancel := context.WithTimeout(ctx, metadataTimeout)
		out, err := s.client.DeleteObjects(callCtx, &s3.DeleteObjectsInput{
			Bucket: aws.String(s.bucket),
			Delete: &types.Delete{Objects: objects, Quiet: aws.Bool(true)},
		})
		cancel()
		if err != nil {
			return removed, unavailable("delete chunks", err)
		}
		removed += len(batch) - len(out.Errors)
		if len(out.Errors) > 0 {
			first := out.Errors[0]
			return removed, fmt.Errorf("%w: delete chunks: %d not removed (first: %s)", ErrUnavailable, len(out.Errors), aws.ToString(first.Code))
		}
	}
	return removed, nil
}

// deleteQuietly removes one object, best effort: the staging sweep removes what is left.
func (s *S3Store) deleteQuietly(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	defer cancel()
	_, _ = s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
}

type s3Staged struct {
	store     *S3Store
	staging   string
	final     string
	committed bool
}

// Commit copies the staging object to the chunk's key on the server side, then removes the
// staging object (a failed removal is left to the staging sweep).
func (c *s3Staged) Commit(ctx context.Context) error {
	callCtx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	_, err := c.store.client.CopyObject(callCtx, &s3.CopyObjectInput{
		Bucket:     aws.String(c.store.bucket),
		Key:        aws.String(c.final),
		CopySource: aws.String(c.store.bucket + "/" + c.staging),
	})
	if err != nil {
		return unavailable("commit chunk", err)
	}
	c.committed = true
	c.store.deleteQuietly(c.staging)
	return nil
}

// Discard removes the staging object; a no-op after Commit.
func (c *s3Staged) Discard() {
	if !c.committed {
		c.store.deleteQuietly(c.staging)
	}
}

// countingReader records how many bytes were read and the first error other than none.
type countingReader struct {
	r   io.Reader
	n   int64
	err error
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if err != nil && c.err == nil {
		c.err = err
	}
	return n, err
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	var noKey *types.NoSuchKey
	var notFound *types.NotFound
	if errors.As(err, &noKey) || errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound")
}

// unavailable wraps a storage failure in ErrUnavailable; a cancelled request keeps its own error.
func unavailable(op string, err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: %w", op, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrUnavailable, op, err)
}

func randomSuffix() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
