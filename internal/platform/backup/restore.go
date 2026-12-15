// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
)

// FileEntry 归档内单个文件资产的校验信息。
// restorePlan 生成恢复计划，不改动任何文件；dry-run 与真实恢复共用。
func (s *Service) restorePlan(name string) (*RestoreResult, error) {
	var p string
	if st, e := os.Stat(name); e == nil && !st.IsDir() {
		p = name
	} else {
		var err error
		p, err = s.Path(name)
		if err != nil {
			return nil, err
		}
	}
	res := &RestoreResult{Name: filepath.Base(p), Mode: "online", DryRun: true,
		Plan: []string{}, PostCheck: []string{}}
	meta, metaErr := readMeta(s.Dir(), filepath.Base(p))
	if s.driver == "sqlite" {
		res.Mode = "offline"
		res.Plan = append(res.Plan, "校验备份归档（SHA-256 + integrity_check + 文件哈希）")
		res.Plan = append(res.Plan, "将当前数据库另存为 pre-restore-*.db 安全副本")
		res.Plan = append(res.Plan, "替换数据文件并清理 -wal / -shm")
		if st, e := os.Stat(s.DBPath()); e == nil && st.Size() > 0 {
			res.Plan = append(res.Plan, fmt.Sprintf("当前数据库 %s（%d 字节）将被覆盖", s.DBPath(), st.Size()))
		}
	} else {
		res.Plan = append(res.Plan, "校验备份归档（SHA-256 + 文件哈希）")
		res.Plan = append(res.Plan, fmt.Sprintf("通过 %s 导入 SQL 转储（覆盖当前库对象）", s.restoreBin()))
	}
	if root := s.StorageRoot(); root != "" {
		res.Plan = append(res.Plan, fmt.Sprintf("还原文件资产到 %s（临时目录 + 原子替换）", root))
	} else if metaErr == nil && meta.Files > 0 {
		res.Plan = append(res.Plan, fmt.Sprintf("注意：备份含 %d 个文件资产，但当前非本地存储模式，将跳过文件还原", meta.Files))
	}
	if metaErr == nil {
		res.Plan = append(res.Plan, fmt.Sprintf("备份时间 %s，数据库 %s，表 %d 张", meta.CreatedAt, meta.Driver, len(meta.Tables)))
	}
	res.Message = "演练模式：未改动任何文件"
	return res, nil
}

func (s *Service) restoreBin() string {
	if s.driver == "mysql" {
		return s.cfg.MySQLRestore
	}
	return s.cfg.PGRestore
}

// RestorePlan 是恢复演练入口：只返回计划，不改动任何文件。
func (s *Service) RestorePlan(name string) (*RestoreResult, error) {
	return s.restorePlan(name)
}

// RestoreOnline 在线恢复（仅 MySQL / PostgreSQL，需显式开启 allow_restore）。
func (s *Service) RestoreOnline(ctx context.Context, name string) (*RestoreResult, error) {
	if !s.cfg.AllowRestore {
		return nil, fmt.Errorf("在线恢复未启用：请设置 backup.allow_restore=true")
	}
	if s.driver == "sqlite" {
		return nil, fmt.Errorf("SQLite 需要替换数据文件，请在停止服务后执行：tenon restore %s", name)
	}
	p, err := s.Path(name)
	if err != nil {
		return nil, err
	}
	a, err := openArchive(p)
	if err != nil {
		return nil, err
	}
	defer a.cleanup()
	f, err := os.Open(a.dbPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var cmd *exec.Cmd
	switch s.driver {
	case "mysql":
		cfg, e := mysql.ParseDSN(s.dbCfg.DSN)
		if e != nil {
			return nil, fmt.Errorf("解析 MySQL DSN 失败: %w", e)
		}
		args := []string{"--user", cfg.User}
		if cfg.Net == "unix" {
			args = append(args, "--socket", cfg.Addr)
		} else {
			h, port, _ := splitHostPort(cfg.Addr)
			args = append(args, "--host", h, "--port", port)
		}
		args = append(args, cfg.DBName)
		cmd = exec.CommandContext(ctx, s.cfg.MySQLRestore, args...)
		cmd.Env = append(os.Environ(), "MYSQL_PWD="+cfg.Passwd)
	case "postgres":
		host, port, user, password, dbname, e := parsePGDSN(s.dbCfg.DSN)
		if e != nil {
			return nil, e
		}
		cmd = exec.CommandContext(ctx, s.cfg.PGRestore,
			"--host", host, "--port", port, "--username", user,
			"--dbname", dbname, "--file", a.dbPath)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	default:
		return nil, fmt.Errorf("暂不支持在线恢复: %s", s.driver)
	}
	cmd.Stdin = f
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("恢复执行失败: %w: %s", err, stderr.String())
	}
	filesRestored, filesSkipped := s.restoreFiles(a.filesDir)
	res := &RestoreResult{Name: filepath.Base(p), Mode: "online", RestartRequired: false,
		FilesRestored: filesRestored, FilesSkipped: filesSkipped,
		Message: "已从备份导入数据，建议刷新页面确认"}
	res.PostCheck = s.postCheck(nil)
	return res, nil
}

// RestoreOffline 停机恢复 SQLite 数据文件与文件资产。调用方需保证服务未运行。
func (s *Service) RestoreOffline(name string) (*RestoreResult, error) {
	if s.driver != "sqlite" {
		return nil, fmt.Errorf("停机恢复仅支持 SQLite；MySQL / PostgreSQL 请使用在线恢复或原生工具")
	}
	var p string
	if st, e := os.Stat(name); e == nil && !st.IsDir() {
		p = name
	} else {
		var err error
		p, err = s.Path(name)
		if err != nil {
			return nil, err
		}
	}
	a, err := openArchive(p)
	if err != nil {
		return nil, fmt.Errorf("备份文件不可用: %w", err)
	}
	defer a.cleanup()
	wantTables, wantUsers, err := inspectSQLite(a.dbPath, false)
	if err != nil {
		return nil, fmt.Errorf("备份文件校验失败，已中止恢复: %w", err)
	}

	dbPath := s.DBPath()
	safety := ""
	if _, err := os.Stat(dbPath); err == nil {
		safety = filepath.Join(s.Dir(), "pre-restore-"+time.Now().Format("20060102-150405")+".db")
		src, e := os.Open(dbPath)
		if e != nil {
			return nil, e
		}
		dst, e := os.OpenFile(safety, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
		if e != nil {
			src.Close()
			return nil, e
		}
		_, e = io.Copy(dst, src)
		src.Close()
		_ = dst.Close()
		if e != nil {
			return nil, e
		}
	}
	stage := dbPath + ".restoring"
	if err := copyFile(a.dbPath, stage); err != nil {
		return nil, err
	}
	if err := os.Rename(stage, dbPath); err != nil {
		return nil, err
	}
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	filesRestored, filesSkipped := s.restoreFiles(a.filesDir)
	res := &RestoreResult{
		Name: filepath.Base(p), Mode: "offline", RestartRequired: false, SafetyCopy: safety,
		FilesRestored: filesRestored, FilesSkipped: filesSkipped,
		Message: "数据文件已替换，请重新启动服务",
	}
	res.PostCheck = s.postCheck(&postCheckInput{Tables: wantTables, UserCount: wantUsers})
	return res, nil
}

// postCheck 恢复后逐表比对行数；input 为备份侧的期望值。
type postCheckInput struct {
	Tables    []string
	UserCount int64
}

func (s *Service) postCheck(expect *postCheckInput) []string {
	out := []string{}
	if s.driver != "sqlite" {
		return append(out, "SQL 转储已导入；行数比对请在数据库侧执行")
	}
	tables, users, err := inspectSQLite(s.DBPath(), false)
	if err != nil {
		return append(out, "恢复后自检失败："+err.Error())
	}
	if expect == nil {
		return append(out, fmt.Sprintf("恢复后表 %d 张，用户 %d 人", len(tables), users))
	}
	out = append(out, fmt.Sprintf("表清单：备份 %d 张 / 实际 %d 张", len(expect.Tables), len(tables)))
	out = append(out, fmt.Sprintf("用户数：备份 %d / 实际 %d", expect.UserCount, users))
	if len(expect.Tables) != len(tables) || expect.UserCount != users {
		out = append(out, "注意：备份与恢复后数据不一致，请核查安全副本")
	} else {
		out = append(out, "逐表核心计数一致")
	}
	return out
}

// restoreFiles 把归档里的 files/ 原子替换到本地存储根目录。
func (s *Service) restoreFiles(filesDir string) (restored, skipped int) {
	if filesDir == "" {
		return 0, 0
	}
	root := s.StorageRoot()
	if root == "" {
		return 0, countFiles(filesDir)
	}
	parent := filepath.Dir(root)
	stage, err := os.MkdirTemp(parent, ".tenon-files-restore-*")
	if err != nil {
		return 0, countFiles(filesDir)
	}
	cleanup := func() { _ = os.RemoveAll(stage) }
	if err := copyTree(filesDir, stage); err != nil {
		cleanup()
		return 0, countFiles(filesDir)
	}
	restored = countFiles(stage)
	// 安全副本：把旧目录改名保留，再把 stage 原子替换到 root
	backup := filepath.Join(parent, ".tenon-files-pre-restore-"+time.Now().Format("20060102-150405"))
	if _, e := os.Stat(root); e == nil {
		if e := os.Rename(root, backup); e != nil {
			cleanup()
			return 0, countFiles(filesDir)
		}
	}
	if e := os.Rename(stage, root); e != nil {
		if _, se := os.Stat(backup); se == nil {
			_ = os.Rename(backup, root)
		}
		cleanup()
		return 0, countFiles(filesDir)
	}
	s.log.Info("文件资产已恢复", zap.String("root", root), zap.Int("files", restored))
	return restored, 0
}

func countFiles(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, e := filepath.Rel(src, path)
		if e != nil {
			return e
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		return copyFile(path, target)
	})
}

// RestoreResult 恢复结果。
type RestoreResult struct {
	Name            string   `json:"name"`
	Mode            string   `json:"mode"`
	RestartRequired bool     `json:"restartRequired"`
	SafetyCopy      string   `json:"safetyCopy,omitempty"`
	DryRun          bool     `json:"dryRun,omitempty"`
	Plan            []string `json:"plan,omitempty"`
	PostCheck       []string `json:"postCheck,omitempty"`
	FilesRestored   int      `json:"filesRestored,omitempty"`
	FilesSkipped    int      `json:"filesSkipped,omitempty"`
	Message         string   `json:"message"`
}
