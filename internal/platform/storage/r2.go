package storage

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// ---- Cloudflare R2 对象存储 ----

// r2Store 使用 R2 的 S3 兼容 API。R2 固定使用 region=auto，不提供建桶能力，
// 桶需要预先在 Cloudflare 控制台创建。
type r2Store struct {
	cli     *minio.Client
	bucket  string
	baseURL string
}

func newR2(cfg config.Storage, log *zap.Logger) (*r2Store, error) {
	r := cfg.R2
	account := strings.TrimSpace(r.AccountID)
	bucket := strings.TrimSpace(r.Bucket)
	access, secret := strings.TrimSpace(r.AccessKey), strings.TrimSpace(r.SecretKey)
	endpoint := strings.TrimSpace(r.Endpoint)
	if endpoint == "" {
		if account == "" {
			return nil, fmt.Errorf("storage.type=r2 但 storage.r2.account_id 为空")
		}
		endpoint = "https://" + account + ".r2.cloudflarestorage.com"
	}
	if bucket == "" {
		return nil, fmt.Errorf("storage.type=r2 但 storage.r2.bucket 为空")
	}
	if access == "" || secret == "" {
		return nil, fmt.Errorf("storage.type=r2 需要同时配置 storage.r2.access_key 与 secret_key")
	}
	secure := true
	switch {
	case strings.HasPrefix(endpoint, "https://"):
		secure, endpoint = true, strings.TrimPrefix(endpoint, "https://")
	case strings.HasPrefix(endpoint, "http://"):
		secure, endpoint = false, strings.TrimPrefix(endpoint, "http://")
	}
	endpoint = strings.TrimSuffix(endpoint, "/")

	cli, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(access, secret, ""),
		Secure: secure,
		// R2 文档约定 region 为 auto，也兼容空值与 us-east-1。
		Region: "auto",
	})
	if err != nil {
		return nil, fmt.Errorf("初始化 R2 存储失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	exists, err := cli.BucketExists(ctx, bucket)
	if err != nil {
		return nil, fmt.Errorf("连接 R2 存储失败（%s）: %w", endpoint, err)
	}
	if !exists {
		return nil, fmt.Errorf("R2 存储桶 %s 不存在，请先在 Cloudflare R2 控制台创建", bucket)
	}

	base := strings.TrimSuffix(strings.TrimSpace(r.PublicURL), "/")
	if base == "" && strings.HasPrefix(strings.TrimSpace(cfg.BaseURL), "http") {
		base = strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")
	}
	if base == "" {
		scheme := "http"
		if secure {
			scheme = "https"
		}
		base = fmt.Sprintf("%s://%s/%s", scheme, endpoint, bucket)
	}
	log.Info("文件存储已启用 Cloudflare R2",
		zap.String("endpoint", endpoint), zap.String("bucket", bucket),
		zap.Bool("ssl", secure), zap.Bool("public_url", base != ""))
	return &r2Store{cli: cli, bucket: bucket, baseURL: base}, nil
}

func (r *r2Store) Kind() string { return "r2" }

func (r *r2Store) Put(ctx context.Context, key string, rd io.Reader, size int64, contentType string) (string, error) {
	key = strings.TrimPrefix(filepath.ToSlash(key), "/")
	_, err := r.cli.PutObject(ctx, r.bucket, key, rd, size, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return "", fmt.Errorf("上传到 R2 失败: %w", err)
	}
	return r.baseURL + "/" + key, nil
}

func (r *r2Store) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	key = strings.TrimPrefix(filepath.ToSlash(key), "/")
	obj, err := r.cli.GetObject(ctx, r.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	// GetObject 是惰性的，Stat 才会真正发起请求并暴露 NoSuchKey
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		return nil, err
	}
	return obj, nil
}

func (r *r2Store) Delete(ctx context.Context, key string) error {
	key = strings.TrimPrefix(filepath.ToSlash(key), "/")
	return r.cli.RemoveObject(ctx, r.bucket, key, minio.RemoveObjectOptions{})
}

func (r *r2Store) Health(ctx context.Context) error {
	ok, err := r.cli.BucketExists(ctx, r.bucket)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("R2 存储桶不存在: %s", r.bucket)
	}
	return nil
}

func (r *r2Store) Close() error { return nil }
