package storage

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// fakeR2 模拟 R2 的 S3 兼容面：只实现测试需要的 HEAD bucket / 对象读写删。
func fakeR2(t *testing.T, bucket string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	objects := map[string][]byte{}
	types := map[string]string{}

	writeErr := func(w http.ResponseWriter, status int, code string) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>` + code + `</Code></Error>`))
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		parts := strings.SplitN(path, "/", 2)
		if len(parts) == 0 || parts[0] == "" {
			writeErr(w, http.StatusNotFound, "NoSuchBucket")
			return
		}
		if parts[0] != bucket {
			writeErr(w, http.StatusNotFound, "NoSuchBucket")
			return
		}
		key := ""
		if len(parts) == 2 {
			key = parts[1]
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case key == "" && r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case key == "":
			writeErr(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			body = decodeAWSChunked(body)
			objects[key] = body
			types[key] = r.Header.Get("Content-Type")
			sum := md5.Sum(body)
			w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodHead || r.Method == http.MethodGet:
			body, ok := objects[key]
			if !ok {
				writeErr(w, http.StatusNotFound, "NoSuchKey")
				return
			}
			w.Header().Set("Content-Length", itoa(len(body)))
			w.Header().Set("Content-Type", types[key])
			sum := md5.Sum(body)
			w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(body)
			}
		case r.Method == http.MethodDelete:
			delete(objects, key)
			delete(types, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
		}
	})
	return httptest.NewServer(handler)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestR2Validation(t *testing.T) {
	cases := []struct {
		name string
		r2   config.R2
		want string
	}{
		{"缺账号", config.R2{Bucket: "b", AccessKey: "a", SecretKey: "s"}, "account_id"},
		{"缺桶", config.R2{AccountID: "acct", AccessKey: "a", SecretKey: "s"}, "bucket"},
		{"缺密钥", config.R2{AccountID: "acct", Bucket: "b"}, "access_key"},
	}
	for _, tc := range cases {
		_, err := New(config.Storage{Type: "r2", R2: tc.r2}, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s 应报错包含 %q，实际: %v", tc.name, tc.want, err)
		}
	}
}

func TestR2AutoSelect(t *testing.T) {
	if got := (config.Storage{Type: "auto", R2: config.R2{AccountID: "a", Bucket: "b"}}).Kind(); got != "r2" {
		t.Fatalf("auto 应识别 R2，实际 %s", got)
	}
	if got := (config.Storage{Type: "r2"}).Kind(); got != "r2" {
		t.Fatalf("显式 r2 类型错误: %s", got)
	}
}

func TestR2PutOpenDeleteHealth(t *testing.T) {
	srv := fakeR2(t, "tenon-r2")
	defer srv.Close()
	cfg := config.Storage{
		Type: "r2",
		R2: config.R2{
			AccountID: "acct", Bucket: "tenon-r2", AccessKey: "ak", SecretKey: "sk",
			Endpoint: srv.URL, PublicURL: "https://cdn.example.com/files",
		},
	}
	m, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("创建 R2 存储失败: %v", err)
	}
	defer m.Close()
	if m.Kind() != "r2" {
		t.Fatalf("Kind 应为 r2，实际 %s", m.Kind())
	}
	// 迁移前的本地记录仍可读。
	if _, ok := m.byKind["local"]; !ok {
		t.Fatal("R2 模式下应保留本地实现用于读取历史文件")
	}
	ctx := context.Background()
	url, err := m.Put(ctx, "2026/12/27/hello.txt", strings.NewReader("hello r2"), int64(len("hello r2")), "text/plain")
	if err != nil {
		t.Fatalf("写入 R2 失败: %v", err)
	}
	if url != "https://cdn.example.com/files/2026/12/27/hello.txt" {
		t.Fatalf("公开 URL 错误: %s", url)
	}
	rc, err := m.Open(ctx, "/2026/12/27/hello.txt")
	if err != nil {
		t.Fatalf("读取 R2 失败: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "hello r2" {
		t.Fatalf("内容不一致: %q", body)
	}
	if _, err := m.Open(ctx, "missing.txt"); err == nil {
		t.Fatal("读取不存在对象应报错")
	}
	if err := m.Health(ctx); err != nil {
		t.Fatalf("健康检查失败: %v", err)
	}
	if err := m.Delete(ctx, "2026/12/27/hello.txt"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := m.Open(ctx, "2026/12/27/hello.txt"); err == nil {
		t.Fatal("删除后应读取失败")
	}
}

func TestR2BucketMissing(t *testing.T) {
	srv := fakeR2(t, "other-bucket")
	defer srv.Close()
	_, err := New(config.Storage{Type: "r2", R2: config.R2{
		AccountID: "acct", Bucket: "tenon-r2", AccessKey: "ak", SecretKey: "sk", Endpoint: srv.URL,
	}}, nil)
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("桶不存在应报错，实际: %v", err)
	}
}

// decodeAWSChunked 还原 minio-go 的 aws-chunked 流式签名请求体。
func decodeAWSChunked(raw []byte) []byte {
	if !bytes.Contains(raw, []byte("chunk-signature=")) {
		return raw
	}
	var out bytes.Buffer
	rest := raw
	for {
		i := bytes.Index(rest, []byte("\r\n"))
		if i < 0 {
			return raw
		}
		line := string(rest[:i])
		rest = rest[i+2:]
		sizeHex := strings.SplitN(line, ";", 2)[0]
		n, err := strconv.ParseInt(strings.TrimSpace(sizeHex), 16, 64)
		if err != nil {
			return raw
		}
		if n == 0 {
			return out.Bytes()
		}
		if int(n) > len(rest) {
			return raw
		}
		out.Write(rest[:n])
		rest = rest[n+2:]
	}
}
