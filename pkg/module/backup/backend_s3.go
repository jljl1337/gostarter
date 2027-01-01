package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type s3Client interface {
	PutObject(ctx context.Context, params *s3.PutObjectInput, optFns ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, params *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	ListObjectsV2(ctx context.Context, params *s3.ListObjectsV2Input, optFns ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	DeleteObject(ctx context.Context, params *s3.DeleteObjectInput, optFns ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
}

// S3Config configures an S3-backed backup backend.
type S3Config struct {
	Bucket          string
	Prefix          string
	Region          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	UsePathStyle    bool
}

// S3Backend stores items as tar archives and snapshot manifests as JSON
// objects in an S3 bucket.
type S3Backend struct {
	bucket string
	prefix string
	client s3Client
}

// NewS3Backend creates an S3 backend using the AWS SDK's default config chain.
// Static credentials are used instead when AccessKeyID is set.
func NewS3Backend(ctx context.Context, cfg S3Config) (*S3Backend, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("S3 bucket is not specified")
	}
	prefix, err := normalizeS3Prefix(cfg.Prefix)
	if err != nil {
		return nil, err
	}
	if (cfg.AccessKeyID == "") != (cfg.SecretAccessKey == "") {
		return nil, fmt.Errorf("S3 access key ID and secret access key must be set together")
	}

	var loadOptions []func(*config.LoadOptions) error
	if cfg.Region != "" {
		loadOptions = append(loadOptions, config.WithRegion(cfg.Region))
	}
	if cfg.AccessKeyID != "" {
		loadOptions = append(loadOptions, config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, cfg.SessionToken),
		))
	}

	awsConfig, err := config.LoadDefaultConfig(ctx, loadOptions...)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	var s3Options []func(*s3.Options)
	if cfg.Endpoint != "" || cfg.UsePathStyle {
		s3Options = append(s3Options, func(o *s3.Options) {
			if cfg.Endpoint != "" {
				o.BaseEndpoint = aws.String(cfg.Endpoint)
			}
			o.UsePathStyle = cfg.UsePathStyle
		})
	}

	return &S3Backend{
		bucket: cfg.Bucket,
		prefix: prefix,
		client: s3.NewFromConfig(awsConfig, s3Options...),
	}, nil
}

func normalizeS3Prefix(prefix string) (string, error) {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return "", nil
	}
	for part := range strings.SplitSeq(prefix, "/") {
		if err := validatePathComponent(part); err != nil {
			return "", fmt.Errorf("invalid S3 prefix %q: %w", prefix, err)
		}
	}
	return prefix, nil
}

func (b *S3Backend) ListItems(ctx context.Context, source string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(source); err != nil {
		return nil, fmt.Errorf("invalid source name: %w", err)
	}

	prefix := b.itemsPrefix(source)
	keys, err := b.listKeys(ctx, prefix)
	if err != nil {
		return nil, fmt.Errorf("failed to list backup items for source %q: %w", source, err)
	}

	names := make([]string, 0, len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(key, prefix)
		if name == "" || name == key || strings.Contains(name, "/") {
			continue
		}
		names = append(names, name)
	}

	slices.Sort(names)
	return names, nil
}

func (b *S3Backend) PutItem(ctx context.Context, source, name, srcDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid item name: %w", err)
	}
	if err := validateItemDir(srcDir); err != nil {
		return fmt.Errorf("invalid backup item %q: %w", name, err)
	}

	tmpFile, err := os.CreateTemp("", "gostarter-backup-s3-item-*.tar")
	if err != nil {
		return fmt.Errorf("failed to create item archive: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := writeItemTar(ctx, tmpFile, srcDir); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("failed to archive backup item %q: %w", name, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close item archive: %w", err)
	}

	archive, err := os.Open(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to open item archive: %w", err)
	}
	defer func() { _ = archive.Close() }()

	info, err := archive.Stat()
	if err != nil {
		return fmt.Errorf("failed to inspect item archive: %w", err)
	}

	if _, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(b.bucket),
		Key:           aws.String(b.itemKey(source, name)),
		Body:          archive,
		ContentLength: aws.Int64(info.Size()),
		ContentType:   aws.String("application/x-tar"),
		IfNoneMatch:   aws.String("*"),
	}); err != nil {
		return fmt.Errorf("failed to store backup item %q for source %q: %w", name, source, err)
	}

	return nil
}

func writeItemTar(ctx context.Context, w io.Writer, srcDir string) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(srcDir, func(filePath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		rel, err := filepath.Rel(srcDir, filePath)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("item contains symbolic link %q", entry.Name())
		}

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if info.IsDir() && !strings.HasSuffix(header.Name, "/") {
			header.Name += "/"
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("item contains unsupported file %q", entry.Name())
		}

		file, err := os.Open(filePath)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func (b *S3Backend) DeleteItem(ctx context.Context, source, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid item name: %w", err)
	}

	if _, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(b.itemKey(source, name)),
	}); err != nil {
		return fmt.Errorf("failed to delete backup item %q for source %q: %w", name, source, err)
	}
	return nil
}

func (b *S3Backend) ListSnapshots(ctx context.Context, source string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(source); err != nil {
		return nil, fmt.Errorf("invalid source name: %w", err)
	}

	prefix := b.snapshotsPrefix(source)
	keys, err := b.listKeys(ctx, prefix)
	if err != nil {
		return nil, fmt.Errorf("failed to list backup snapshots for source %q: %w", source, err)
	}

	ids := make([]string, 0, len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(key, prefix)
		if name == "" || name == key || strings.Contains(name, "/") {
			continue
		}
		if id, ok := strings.CutSuffix(name, ".json"); ok {
			ids = append(ids, id)
		}
	}

	slices.Sort(ids)
	return ids, nil
}

func (b *S3Backend) PutSnapshot(ctx context.Context, source, id string, manifest []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(id); err != nil {
		return fmt.Errorf("invalid snapshot ID: %w", err)
	}
	if len(manifest) == 0 {
		return fmt.Errorf("snapshot manifest cannot be empty")
	}

	if _, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(b.bucket),
		Key:           aws.String(b.snapshotKey(source, id)),
		Body:          bytes.NewReader(manifest),
		ContentLength: aws.Int64(int64(len(manifest))),
		ContentType:   aws.String("application/json"),
		IfNoneMatch:   aws.String("*"),
	}); err != nil {
		return fmt.Errorf("failed to store backup snapshot %q for source %q: %w", id, source, err)
	}
	return nil
}

func (b *S3Backend) GetSnapshot(ctx context.Context, source, id string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(source); err != nil {
		return nil, fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(id); err != nil {
		return nil, fmt.Errorf("invalid snapshot ID: %w", err)
	}

	output, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(b.snapshotKey(source, id)),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read backup snapshot %q for source %q: %w", id, source, err)
	}
	defer func() { _ = output.Body.Close() }()

	data, err := io.ReadAll(output.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read backup snapshot %q for source %q: %w", id, source, err)
	}
	return data, nil
}

func (b *S3Backend) DeleteSnapshot(ctx context.Context, source, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(id); err != nil {
		return fmt.Errorf("invalid snapshot ID: %w", err)
	}

	if _, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(b.snapshotKey(source, id)),
	}); err != nil {
		return fmt.Errorf("failed to delete backup snapshot %q for source %q: %w", id, source, err)
	}
	return nil
}

func (b *S3Backend) listKeys(ctx context.Context, prefix string) ([]string, error) {
	var (
		keys  []string
		token *string
	)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		output, err := b.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(b.bucket),
			Prefix:            aws.String(prefix),
			ContinuationToken: token,
		})
		if err != nil {
			return nil, err
		}
		for _, object := range output.Contents {
			keys = append(keys, aws.ToString(object.Key))
		}
		if !aws.ToBool(output.IsTruncated) {
			return keys, nil
		}
		if output.NextContinuationToken == nil || *output.NextContinuationToken == "" {
			return nil, fmt.Errorf("S3 listing was truncated without a continuation token")
		}
		token = output.NextContinuationToken
	}
}

func (b *S3Backend) itemKey(source, name string) string {
	return b.key(source, localItemsDir, name)
}

func (b *S3Backend) snapshotKey(source, id string) string {
	return b.key(source, localSnapshotsDir, id+".json")
}

func (b *S3Backend) itemsPrefix(source string) string {
	return b.key(source, localItemsDir) + "/"
}

func (b *S3Backend) snapshotsPrefix(source string) string {
	return b.key(source, localSnapshotsDir) + "/"
}

func (b *S3Backend) key(parts ...string) string {
	if b.prefix == "" {
		return path.Join(parts...)
	}
	all := make([]string, 0, len(parts)+1)
	all = append(all, b.prefix)
	all = append(all, parts...)
	return path.Join(all...)
}
