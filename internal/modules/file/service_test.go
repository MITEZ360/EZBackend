package file

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

// newTestService 用临时目录做本地存储，不碰网络也不需要外部服务。
func newTestService(t *testing.T, tweak func(*config.Storage)) (*Service, *gorm.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "file.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.File{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	storageCfg := config.Storage{Type: "local", LocalDir: filepath.Join(dir, "files"), MaxSize: 1 << 20}
	if tweak != nil {
		tweak(&storageCfg)
	}
	store, err := storage.New(storageCfg, zap.NewNop())
	if err != nil {
		t.Fatalf("创建存储失败: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{Storage: storageCfg}
	return NewService(db, cfg, store, zap.NewNop()), db, storageCfg.LocalDir
}

// uploadHeader 构造一个真实的 multipart 文件头，避免用假的 FileHeader 骗过自己。
func uploadHeader(t *testing.T, name string, content []byte, contentType string) *multipart.FileHeader {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatalf("构造 multipart 失败: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("写入内容失败: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("关闭 multipart 失败: %v", err)
	}

	reader := multipart.NewReader(body, w.Boundary())
	form, err := reader.ReadForm(int64(len(content)) + 1024)
	if err != nil {
		t.Fatalf("解析 multipart 失败: %v", err)
	}
	t.Cleanup(func() { _ = form.RemoveAll() })
	return form.File["file"][0]
}

func isCode(err error, code int) bool {
	e, ok := err.(*errs.Error)
	return ok && e.Code == code
}

func TestUploadStoresFileAndMetadata(t *testing.T) {
	svc, _, dir := newTestService(t, nil)
	ctx := context.Background()
	content := []byte("hello tenon")

	fh := uploadHeader(t, "note.txt", content, "text/plain")
	f, err := svc.Upload(ctx, fh, "u1")
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if f.ID == "" {
		t.Fatal("应生成文件记录主键")
	}
	if f.Size != int64(len(content)) {
		t.Fatalf("大小记录不对: %d", f.Size)
	}
	if f.Ext != ".txt" || f.Storage != "local" {
		t.Fatalf("元数据不对: %+v", f)
	}
	if f.Hash == "" {
		t.Fatal("应记录内容摘要（用于去重排查）")
	}
	// 按年月日分目录，避免单目录几十万文件
	if filepath.Dir(f.Path) == "." {
		t.Fatalf("存储路径应带日期分层: %s", f.Path)
	}
	if _, statErr := os.Stat(filepath.Join(dir, filepath.FromSlash(f.Path))); statErr != nil {
		t.Fatalf("文件没有真正落盘: %v", statErr)
	}
}

func TestUploadNormalizesFilename(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	fh := uploadHeader(t, "../../etc/passwd.txt", []byte("x"), "text/plain")
	f, err := svc.Upload(context.Background(), fh, "u1")
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	// 原始文件名只作展示，绝不能带着路径穿越落进记录里
	if f.Name != "passwd.txt" {
		t.Fatalf("文件名应被净化，实际 %q", f.Name)
	}
}

func TestUploadRejectsOversize(t *testing.T) {
	svc, _, _ := newTestService(t, func(s *config.Storage) { s.MaxSize = 4 })
	fh := uploadHeader(t, "a.txt", []byte("12345"), "text/plain")

	_, err := svc.Upload(context.Background(), fh, "u1")
	if !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("超过上限应 400，实际 %v", err)
	}
}

func TestUploadRejectsDisallowedExt(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	ctx := context.Background()

	// SVG 是可执行脚本的文档类型，默认白名单里刻意不含它
	fh := uploadHeader(t, "evil.svg", []byte("<svg onload=alert(1)>"), "image/svg+xml")
	_, err := svc.Upload(ctx, fh, "u1")
	if !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("不允许的类型应 400，实际 %v", err)
	}

	// 扩展名大小写不敏感：.PNG 与 .png 等价
	fh = uploadHeader(t, "PIC.PNG", []byte("x"), "image/png")
	if _, err := svc.Upload(ctx, fh, "u1"); err != nil {
		t.Fatalf("大写扩展名应放行: %v", err)
	}
}

func TestUploadHonoursCustomAllowList(t *testing.T) {
	svc, _, _ := newTestService(t, func(s *config.Storage) { s.AllowExt = []string{".csv"} })
	ctx := context.Background()

	if _, err := svc.Upload(ctx, uploadHeader(t, "a.csv", []byte("a,b"), "text/csv"), "u1"); err != nil {
		t.Fatalf("白名单内的类型应放行: %v", err)
	}
	// 配了白名单就以它为准，默认列表不再生效
	if _, err := svc.Upload(ctx, uploadHeader(t, "a.txt", []byte("x"), "text/plain"), "u1"); !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("白名单外的类型应 400，实际 %v", err)
	}
}

func TestListSearchAndOrder(t *testing.T) {
	svc, db, _ := newTestService(t, nil)
	ctx := context.Background()
	for _, f := range []*model.File{
		{Base: model.Base{ID: "f1"}, Name: "报表.csv", Path: "a", Ext: ".csv", Size: 10},
		{Base: model.Base{ID: "f2"}, Name: "照片.png", Path: "b", Ext: ".png", Size: 99},
	} {
		if err := db.Create(f).Error; err != nil {
			t.Fatal(err)
		}
	}

	p := &query.Params{Page: 1, PageSize: 20, Filters: map[string]string{}}
	list, total, err := svc.List(ctx, p)
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}
	if total != 2 || len(list) != 2 {
		t.Fatalf("列表数量不对: %d", total)
	}

	p.Keyword = "报表"
	_, total, _ = svc.List(ctx, p)
	if total != 1 {
		t.Fatalf("关键字过滤应命中 1 条，实际 %d", total)
	}

	p = &query.Params{Page: 1, PageSize: 20, Sort: "size", Filters: map[string]string{}}
	list, _, _ = svc.List(ctx, p)
	if list[0].ID != "f1" {
		t.Fatalf("按大小升序应把小的排前面，实际 %s", list[0].ID)
	}
}

func TestDeleteRemovesObjectAndRecord(t *testing.T) {
	svc, db, dir := newTestService(t, nil)
	ctx := context.Background()
	f, err := svc.Upload(ctx, uploadHeader(t, "a.txt", []byte("x"), "text/plain"), "u1")
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.Delete(ctx, f.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	// 元数据走软删除：记录还在（可追溯），但默认查询查不到
	var n int64
	db.Unscoped().Model(&model.File{}).Where("id = ?", f.ID).Count(&n)
	if n != 1 {
		t.Fatalf("删除应是软删除，记录仍应存在，实际 %d", n)
	}
	if _, err := svc.Get(ctx, f.ID); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("删除后应查不到，实际 %v", err)
	}
	// 物理文件要真的删掉，否则磁盘只增不减
	if exists(filepath.Join(dir, filepath.FromSlash(f.Path))) {
		t.Fatal("存储对象应被删除")
	}

	if err := svc.Delete(ctx, "nope"); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("删除不存在的文件应 404，实际 %v", err)
	}
}

func TestDeleteToleratesMissingObject(t *testing.T) {
	svc, db, dir := newTestService(t, nil)
	ctx := context.Background()
	// 元数据还在、物理文件已被运维清掉：删除仍应成功（只记警告）
	if err := db.Create(&model.File{Base: model.Base{ID: "f9"}, Name: "gone.txt",
		Path: "2026/01/01/gone.txt", Storage: "local"}).Error; err != nil {
		t.Fatal(err)
	}
	_ = dir
	if err := svc.Delete(ctx, "f9"); err != nil {
		t.Fatalf("物理文件丢失时删除仍应成功: %v", err)
	}
}

func TestOpenReturnsContent(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	ctx := context.Background()
	f, err := svc.Upload(ctx, uploadHeader(t, "a.txt", []byte("payload"), "text/plain"), "u1")
	if err != nil {
		t.Fatal(err)
	}

	rc, meta, err := svc.Open(ctx, f.ID)
	if err != nil {
		t.Fatalf("打开失败: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "payload" {
		t.Fatalf("内容不对: %q", got)
	}
	if meta.Name != "a.txt" {
		t.Fatalf("应带回元数据供下载命名: %+v", meta)
	}
}

func TestOpenMissingFileReportsNotFound(t *testing.T) {
	svc, db, _ := newTestService(t, nil)
	ctx := context.Background()
	if err := db.Create(&model.File{Base: model.Base{ID: "f1"}, Name: "a.txt",
		Path: "no/such/file.txt", Storage: "local"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Open(ctx, "f1"); !isCode(err, errs.CodeNotFound) {
		t.Fatalf("物理文件丢失应 404 而不是 500，实际 %v", err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
