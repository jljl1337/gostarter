package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type fakeS3Client struct {
	mu       sync.Mutex
	objects  map[string][]byte
	pageSize int
}

func newFakeS3Client() *fakeS3Client {
	return &fakeS3Client{objects: make(map[string][]byte)}
}

func (f *fakeS3Client) PutObject(ctx context.Context, params *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	key := aws.ToString(params.Key)
	if params.IfNoneMatch != nil && *params.IfNoneMatch == "*" {
		if _, exists := f.objects[key]; exists {
			return nil, fmt.Errorf("object %q already exists", key)
		}
	}
	data, err := io.ReadAll(params.Body)
	if err != nil {
		return nil, err
	}
	f.objects[key] = data
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeS3Client) GetObject(ctx context.Context, params *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	key := aws.ToString(params.Key)
	data, exists := f.objects[key]
	if !exists {
		return nil, fmt.Errorf("object %q not found", key)
	}
	return &s3.GetObjectOutput{
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: aws.Int64(int64(len(data))),
	}, nil
}

func (f *fakeS3Client) ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	prefix := aws.ToString(params.Prefix)
	var keys []string
	for key := range f.objects {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	offset := 0
	if params.ContinuationToken != nil && *params.ContinuationToken != "" {
		parsed, err := strconv.Atoi(*params.ContinuationToken)
		if err != nil {
			return nil, err
		}
		offset = parsed
	}

	end := len(keys)
	if f.pageSize > 0 && offset+f.pageSize < end {
		end = offset + f.pageSize
	}
	if offset > len(keys) {
		offset = len(keys)
	}
	if end < offset {
		end = offset
	}

	contents := make([]types.Object, 0, end-offset)
	for _, key := range keys[offset:end] {
		contents = append(contents, types.Object{Key: aws.String(key)})
	}

	output := &s3.ListObjectsV2Output{
		Contents:    contents,
		IsTruncated: aws.Bool(end < len(keys)),
	}
	if end < len(keys) {
		output.NextContinuationToken = aws.String(strconv.Itoa(end))
	}
	return output, nil
}

func (f *fakeS3Client) DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	delete(f.objects, aws.ToString(params.Key))
	return &s3.DeleteObjectOutput{}, nil
}

func newTestS3Backend(client s3Client, prefix string) *S3Backend {
	return &S3Backend{
		bucket: "test-bucket",
		prefix: prefix,
		client: client,
	}
}

func TestS3BackendItems(t *testing.T) {
	ctx := context.Background()
	client := newFakeS3Client()
	backend := newTestS3Backend(client, "backups")

	const source = "test"
	srcDir := filepath.Join(t.TempDir(), "item-a")
	writeTestFile(t, filepath.Join(srcDir, "nested", "data.txt"), []byte("hello"), 0o640)
	if err := os.MkdirAll(filepath.Join(srcDir, "empty"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	if err := backend.PutItem(ctx, source, "item-a", srcDir); err != nil {
		t.Fatalf("PutItem() error = %v", err)
	}
	if _, err := os.Stat(srcDir); err != nil {
		t.Fatalf("PutItem() removed source directory: %v", err)
	}

	key := backend.itemKey(source, "item-a")
	archive, exists := client.objects[key]
	if !exists {
		t.Fatalf("object %q was not stored", key)
	}
	if got := readTarFile(t, archive, "nested/data.txt"); string(got) != "hello" {
		t.Fatalf("archived file = %q, want %q", got, "hello")
	}
	if !tarContains(t, archive, "empty/") {
		t.Fatalf("archive does not contain empty directory entry")
	}

	duplicateSrc := filepath.Join(t.TempDir(), "duplicate")
	writeTestFile(t, filepath.Join(duplicateSrc, "data.txt"), []byte("replacement"), 0o600)
	if err := backend.PutItem(ctx, source, "item-a", duplicateSrc); err == nil {
		t.Fatalf("PutItem() duplicate error = nil, want error")
	}
	if got := readTarFile(t, client.objects[key], "nested/data.txt"); string(got) != "hello" {
		t.Fatalf("duplicate PutItem changed content to %q", got)
	}

	secondSrc := filepath.Join(t.TempDir(), "item-b")
	writeTestFile(t, filepath.Join(secondSrc, "data.txt"), []byte("second"), 0o600)
	if err := backend.PutItem(ctx, source, "item-b", secondSrc); err != nil {
		t.Fatalf("PutItem(item-b) error = %v", err)
	}

	items, err := backend.ListItems(ctx, source)
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"item-a", "item-b"}) {
		t.Fatalf("ListItems() = %v, want [item-a item-b]", items)
	}

	if err := backend.DeleteItem(ctx, source, "item-a"); err != nil {
		t.Fatalf("DeleteItem() error = %v", err)
	}
	if err := backend.DeleteItem(ctx, source, "item-a"); err != nil {
		t.Fatalf("DeleteItem() missing item error = %v", err)
	}

	items, err = backend.ListItems(ctx, source)
	if err != nil {
		t.Fatalf("ListItems() after delete error = %v", err)
	}
	if !slices.Equal(items, []string{"item-b"}) {
		t.Fatalf("ListItems() after delete = %v, want [item-b]", items)
	}
}

func TestS3BackendSnapshots(t *testing.T) {
	ctx := context.Background()
	client := newFakeS3Client()
	backend := newTestS3Backend(client, "backups")

	const source = "test"
	if err := backend.PutSnapshot(ctx, source, "snap-b", []byte("second")); err != nil {
		t.Fatalf("PutSnapshot(snap-b) error = %v", err)
	}
	if err := backend.PutSnapshot(ctx, source, "snap-a", []byte("first")); err != nil {
		t.Fatalf("PutSnapshot(snap-a) error = %v", err)
	}

	if err := backend.PutSnapshot(ctx, source, "snap-a", []byte("replacement")); err == nil {
		t.Fatalf("PutSnapshot() duplicate error = nil, want error")
	}

	got, err := backend.GetSnapshot(ctx, source, "snap-a")
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}
	if string(got) != "first" {
		t.Fatalf("GetSnapshot() = %q, want %q", got, "first")
	}

	ids, err := backend.ListSnapshots(ctx, source)
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if !slices.Equal(ids, []string{"snap-a", "snap-b"}) {
		t.Fatalf("ListSnapshots() = %v, want [snap-a snap-b]", ids)
	}

	if err := backend.DeleteSnapshot(ctx, source, "snap-a"); err != nil {
		t.Fatalf("DeleteSnapshot() error = %v", err)
	}
	if err := backend.DeleteSnapshot(ctx, source, "snap-a"); err != nil {
		t.Fatalf("DeleteSnapshot() missing error = %v", err)
	}
	if _, err := backend.GetSnapshot(ctx, source, "snap-a"); err == nil {
		t.Fatalf("GetSnapshot() after delete error = nil, want error")
	}
}

func TestS3BackendSeparatesSources(t *testing.T) {
	ctx := context.Background()
	client := newFakeS3Client()
	client.pageSize = 1
	backend := newTestS3Backend(client, "backups")

	for i, source := range []string{"first", "second"} {
		srcDir := filepath.Join(t.TempDir(), "same")
		writeTestFile(t, filepath.Join(srcDir, "data.txt"), []byte(source), 0o600)
		if err := backend.PutItem(ctx, source, fmt.Sprintf("item-%d", i), srcDir); err != nil {
			t.Fatalf("PutItem(%s) error = %v", source, err)
		}
		if err := backend.PutSnapshot(ctx, source, fmt.Sprintf("snap-%d", i), []byte(source)); err != nil {
			t.Fatalf("PutSnapshot(%s) error = %v", source, err)
		}
	}

	for i, source := range []string{"first", "second"} {
		items, err := backend.ListItems(ctx, source)
		if err != nil {
			t.Fatalf("ListItems(%s) error = %v", source, err)
		}
		want := []string{fmt.Sprintf("item-%d", i)}
		if !slices.Equal(items, want) {
			t.Fatalf("ListItems(%s) = %v, want %v", source, items, want)
		}

		ids, err := backend.ListSnapshots(ctx, source)
		if err != nil {
			t.Fatalf("ListSnapshots(%s) error = %v", source, err)
		}
		wantIDs := []string{fmt.Sprintf("snap-%d", i)}
		if !slices.Equal(ids, wantIDs) {
			t.Fatalf("ListSnapshots(%s) = %v, want %v", source, ids, wantIDs)
		}
	}

	if items, err := backend.ListItems(ctx, "missing"); err != nil || len(items) != 0 {
		t.Fatalf("ListItems(missing) = %v, %v; want empty", items, err)
	}
	if ids, err := backend.ListSnapshots(ctx, "missing"); err != nil || len(ids) != 0 {
		t.Fatalf("ListSnapshots(missing) = %v, %v; want empty", ids, err)
	}
}

func TestS3BackendRejectsInvalidItems(t *testing.T) {
	ctx := context.Background()
	client := newFakeS3Client()
	backend := newTestS3Backend(client, "backups")

	const source = "test"
	emptyDir := t.TempDir()
	if err := backend.PutItem(ctx, source, "empty", emptyDir); err == nil {
		t.Fatalf("PutItem() empty item error = nil, want error")
	}

	symlinkDir := t.TempDir()
	if err := os.Symlink("target.txt", filepath.Join(symlinkDir, "link.txt")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := backend.PutItem(ctx, source, "symlink", symlinkDir); err == nil {
		t.Fatalf("PutItem() symlink item error = nil, want error")
	}

	for _, name := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		srcDir := t.TempDir()
		writeTestFile(t, filepath.Join(srcDir, "file.txt"), []byte("x"), 0o600)
		if err := backend.PutItem(ctx, source, name, srcDir); err == nil {
			t.Errorf("PutItem() with name %q error = nil, want error", name)
		}
	}
	for _, invalidSource := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		srcDir := t.TempDir()
		writeTestFile(t, filepath.Join(srcDir, "file.txt"), []byte("x"), 0o600)
		if err := backend.PutItem(ctx, invalidSource, "item", srcDir); err == nil {
			t.Errorf("PutItem() with source %q error = nil, want error", invalidSource)
		}
	}
	if len(client.objects) != 0 {
		t.Fatalf("invalid PutItem calls stored %d object(s), want 0", len(client.objects))
	}
}

func TestS3BackendRejectsInvalidSnapshots(t *testing.T) {
	ctx := context.Background()
	client := newFakeS3Client()
	backend := newTestS3Backend(client, "backups")

	const source = "test"
	for _, id := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		if err := backend.PutSnapshot(ctx, source, id, []byte("data")); err == nil {
			t.Errorf("PutSnapshot() with ID %q error = nil, want error", id)
		}
		if _, err := backend.GetSnapshot(ctx, source, id); err == nil {
			t.Errorf("GetSnapshot() with ID %q error = nil, want error", id)
		}
		if err := backend.DeleteSnapshot(ctx, source, id); err == nil {
			t.Errorf("DeleteSnapshot() with ID %q error = nil, want error", id)
		}
	}
	if err := backend.PutSnapshot(ctx, source, "snap", nil); err == nil {
		t.Fatalf("PutSnapshot() empty manifest error = nil, want error")
	}
}

func TestS3BackendContextCancellation(t *testing.T) {
	client := newFakeS3Client()
	backend := newTestS3Backend(client, "")
	srcDir := t.TempDir()
	writeTestFile(t, filepath.Join(srcDir, "file.txt"), []byte("x"), 0o600)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := backend.ListItems(ctx, "test"); !errors.Is(err, context.Canceled) {
		t.Errorf("ListItems() error = %v, want context.Canceled", err)
	}
	if err := backend.PutItem(ctx, "test", "item", srcDir); !errors.Is(err, context.Canceled) {
		t.Errorf("PutItem() error = %v, want context.Canceled", err)
	}
	if err := backend.DeleteItem(ctx, "test", "item"); !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteItem() error = %v, want context.Canceled", err)
	}
	if _, err := backend.ListSnapshots(ctx, "test"); !errors.Is(err, context.Canceled) {
		t.Errorf("ListSnapshots() error = %v, want context.Canceled", err)
	}
	if err := backend.PutSnapshot(ctx, "test", "snap", []byte("data")); !errors.Is(err, context.Canceled) {
		t.Errorf("PutSnapshot() error = %v, want context.Canceled", err)
	}
	if _, err := backend.GetSnapshot(ctx, "test", "snap"); !errors.Is(err, context.Canceled) {
		t.Errorf("GetSnapshot() error = %v, want context.Canceled", err)
	}
	if err := backend.DeleteSnapshot(ctx, "test", "snap"); !errors.Is(err, context.Canceled) {
		t.Errorf("DeleteSnapshot() error = %v, want context.Canceled", err)
	}
}

func TestS3BackendConfigValidation(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		cfg  S3Config
	}{
		{name: "missing bucket", cfg: S3Config{}},
		{name: "invalid prefix", cfg: S3Config{Bucket: "bucket", Prefix: "a//b"}},
		{name: "escaping prefix", cfg: S3Config{Bucket: "bucket", Prefix: "a/../b"}},
		{name: "access key without secret", cfg: S3Config{Bucket: "bucket", AccessKeyID: "key"}},
		{name: "secret without access key", cfg: S3Config{Bucket: "bucket", SecretAccessKey: "secret"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewS3Backend(ctx, tt.cfg); err == nil {
				t.Fatalf("NewS3Backend() error = nil, want error")
			}
		})
	}
}

func TestNormalizeS3Prefix(t *testing.T) {
	for input, want := range map[string]string{
		"":            "",
		"/":           "",
		"backups":     "backups",
		"/backups/":   "backups",
		"app/backups": "app/backups",
	} {
		got, err := normalizeS3Prefix(input)
		if err != nil {
			t.Fatalf("normalizeS3Prefix(%q) error = %v", input, err)
		}
		if got != want {
			t.Fatalf("normalizeS3Prefix(%q) = %q, want %q", input, got, want)
		}
	}
}

func readTarFile(t *testing.T, archive []byte, name string) []byte {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			t.Fatalf("tar archive does not contain %q", name)
		}
		if err != nil {
			t.Fatalf("reading tar archive: %v", err)
		}
		if header.Name != name {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("reading tar entry %q: %v", name, err)
		}
		return data
	}
}

func tarContains(t *testing.T, archive []byte, name string) bool {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return false
		}
		if err != nil {
			t.Fatalf("reading tar archive: %v", err)
		}
		if header.Name == name {
			return true
		}
	}
}
