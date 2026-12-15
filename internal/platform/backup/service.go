// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// FileEntry 归档内单个文件资产的校验信息。
type FileEntry struct {
	Path   string `json:"path"` // 相对存储根目录，使用 /
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Meta 备份产物元信息，与备份文件同名、后缀 .meta.json。
type Meta struct {
	Name        string      `json:"name"`
	Driver      string      `json:"driver"`
	CreatedAt   string      `json:"createdAt"`
	Size        int64       `json:"size"`
	Compressed  bool        `json:"compressed"`
	SHA256      string      `json:"sha256"`
	Tables      []string    `json:"tables,omitempty"`
	UserCount   int64       `json:"userCount,omitempty"`
	Files       int         `json:"files"`                 // 归档内文件资产数量
	FileBytes   int64       `json:"fileBytes"`             // 文件资产总字节
	StorageRoot string      `json:"storageRoot,omitempty"` // 备份时的本地存储根目录
	StorageMode string      `json:"storageMode"`           // local / s3 / 其它
	FileList    []FileEntry `json:"fileList,omitempty"`    // 文件清单（含 SHA-256）
}

// File 列表项。
type File struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	CreatedAt  string `json:"createdAt"`
	Size       int64  `json:"size"`
	Compressed bool   `json:"compressed"`
	SHA256     string `json:"sha256"`
	Verified   bool   `json:"verified"`
	Files      int    `json:"files,omitempty"`
	FileBytes  int64  `json:"fileBytes,omitempty"`
}

// Service 数据库与文件资产备份、恢复。
type Service struct {
	db         *gorm.DB
	cfg        config.Backup
	dbCfg      config.DB
	storageCfg config.Storage
	driver     string
	log        *zap.Logger
}

// NewService 创建备份服务。storageCfg 用于把本地文件资产纳入归档。
func NewService(db *gorm.DB, cfg config.Backup, dbCfg config.DB, storageCfg config.Storage, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{db: db, cfg: cfg, dbCfg: dbCfg, storageCfg: storageCfg, driver: dbCfg.ResolveDriver(), log: log}
}

// Dir 返回备份目录（绝对路径）。
func (s *Service) Dir() string {
	abs, err := filepath.Abs(s.cfg.EffectiveDir())
	if err != nil {
		return s.cfg.EffectiveDir()
	}
	return abs
}

func (s *Service) ensureDir() error {
	return os.MkdirAll(s.Dir(), 0o750)
}

// DBPath 返回 SQLite 主库文件路径。
func (s *Service) DBPath() string {
	p := strings.TrimPrefix(strings.TrimSpace(s.dbCfg.DSN), "file:")
	if p == "" {
		p = "data/tenon.db"
	}
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	return p
}

// StorageRoot 返回本地存储根目录（绝对路径）；非本地模式返回空串。
func (s *Service) StorageRoot() string {
	if s.storageCfg.Kind() != "local" {
		return ""
	}
	root := strings.TrimSpace(s.storageCfg.LocalDir)
	if root == "" {
		return ""
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return root
	}
	return abs
}

// Backup 立即生成一份备份，返回元信息。
// 新格式为 tar 容器（含 database.db / files/ / manifest.json），旧格式纯 .db/.sql 仍可读取。
func (s *Service) Backup(ctx context.Context) (*Meta, error) {
	if err := s.ensureDir(); err != nil {
		return nil, fmt.Errorf("创建备份目录失败: %w", err)
	}
	stamp := time.Now().Format("20060102-150405")
	ext := ".tar"
	if s.driver != "sqlite" {
		ext = ".sql.tar"
	}
	name := fmt.Sprintf("tenon-%s-%s%s", s.driver, stamp, ext)
	if s.cfg.Compress {
		name += ".gz"
	}
	final := filepath.Join(s.Dir(), name)
	for i := 2; ; i++ {
		if _, err := os.Stat(final); errors.Is(err, os.ErrNotExist) {
			break
		}
		base := strings.TrimSuffix(name, ".gz")
		base = strings.TrimSuffix(base, ".tar")
		tail := ".tar"
		if strings.Contains(name, ".sql.tar") {
			tail = ".sql.tar"
		}
		name = fmt.Sprintf("%s-%d%s%s", base, i, tail, map[bool]string{true: ".gz", false: ""}[s.cfg.Compress])
		final = filepath.Join(s.Dir(), name)
	}

	tmp := filepath.Join(s.Dir(), ".tmp-"+stamp+"-"+randomSuffix(6))
	defer os.Remove(tmp)

	switch s.driver {
	case "sqlite":
		if err := s.dumpSQLite(ctx, tmp); err != nil {
			return nil, err
		}
	case "mysql":
		if err := s.dumpMySQL(ctx, tmp); err != nil {
			return nil, err
		}
	case "postgres":
		if err := s.dumpPostgres(ctx, tmp); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("暂不支持备份数据库驱动: %s", s.driver)
	}

	// 收集本地文件资产清单（对象存储模式返回空并标注）
	fileList, err := s.collectFiles()
	if err != nil {
		return nil, err
	}
	dbName := "database.db"
	if s.driver != "sqlite" {
		dbName = "database.sql"
	}
	sum, size, err := packBackup(tmp, final, s.cfg.Compress, dbName, fileList, s.filesDir())
	if err != nil {
		return nil, err
	}
	var fileBytes int64
	for _, f := range fileList {
		fileBytes += f.Size
	}
	mode := s.storageCfg.Kind()
	if mode == "" {
		mode = "none"
	}
	meta := &Meta{
		Name: name, Driver: s.driver, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Size: size, Compressed: s.cfg.Compress, SHA256: sum,
		Files: len(fileList), FileBytes: fileBytes, StorageRoot: s.filesDir(),
		StorageMode: mode, FileList: fileList,
	}
	if s.driver == "sqlite" {
		if tables, users, err := inspectSQLite(tmp, false); err == nil {
			meta.Tables = tables
			meta.UserCount = users
		}
	}
	if err := writeMeta(s.Dir(), meta); err != nil {
		return nil, err
	}
	if err := s.prune(); err != nil {
		s.log.Warn("清理过期备份失败", zap.Error(err))
	}
	s.log.Info("数据库与文件资产备份完成",
		zap.String("file", name), zap.Int64("size", size), zap.Int("files", len(fileList)))
	return meta, nil
}

func (s *Service) filesDir() string {
	if s.storageCfg.Kind() == "local" {
		return s.storageCfg.LocalDir
	}
	return ""
}

// collectFiles 遍历本地存储目录，生成 (相对路径, 大小, SHA-256) 清单。
func (s *Service) collectFiles() ([]FileEntry, error) {
	root := s.StorageRoot()
	if root == "" {
		return nil, nil
	}
	st, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取文件资产目录失败: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("文件资产路径不是目录: %s", root)
	}
	entries := make([]FileEntry, 0)
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // 跳过无法访问的条目，避免单个坏文件导致整份备份失败
		}
		if d.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return nil
		}
		sum, e := fileSHA256(path)
		if e != nil {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return nil
		}
		entries = append(entries, FileEntry{Path: filepath.ToSlash(rel), Size: info.Size(), SHA256: sum})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}
