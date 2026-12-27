package auth

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"github.com/MITEZ360/tenon/pkg/errs"
)

func uploadHeader(t *testing.T, filename string, data []byte) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("构造 multipart 失败: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("写 multipart 失败: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("关闭 multipart 失败: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	_, fh, err := req.FormFile("file")
	if err != nil {
		t.Fatalf("解析上传文件失败: %v", err)
	}
	return fh
}

func TestUploadAvatar(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "avatar-user")

	dir := t.TempDir()
	store, err := storage.New(config.Storage{Type: "local", LocalDir: dir, BaseURL: "/uploads"}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建测试存储失败: %v", err)
	}
	h.storage = store

	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	url, err := h.UploadAvatar(ctx, u.ID, uploadHeader(t, "me.png", png))
	wantOK(t, err)
	if !strings.HasPrefix(url, "/uploads/avatars/"+u.ID+"/") || !strings.HasSuffix(url, ".png") {
		t.Fatalf("头像地址不符: %q", url)
	}
	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.Avatar != url {
		t.Fatalf("用户头像未更新: %q != %q", got.Avatar, url)
	}
	key := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(url, "/uploads/")))
	if _, err := os.Stat(key); err != nil {
		t.Fatalf("头像文件未落盘: %v", err)
	}

	// 关闭开关后拒绝上传。
	h.SetSysConfig(stubSysConfig{"profile.avatar_editable": "false"})
	_, err = h.UploadAvatar(ctx, u.ID, uploadHeader(t, "me.png", png))
	wantCode(t, err, errs.CodeForbidden)
	h.SetSysConfig(nil)

	// 伪装成 png 的文本必须按内容嗅探拦下；SVG 明确不支持。
	_, err = h.UploadAvatar(ctx, u.ID, uploadHeader(t, "fake.png", []byte("not an image")))
	wantCode(t, err, errs.CodeBadRequest)
	_, err = h.UploadAvatar(ctx, u.ID, uploadHeader(t, "x.svg", []byte("<svg></svg>")))
	wantCode(t, err, errs.CodeBadRequest)
}
