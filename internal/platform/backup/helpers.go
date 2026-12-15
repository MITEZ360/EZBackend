// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// FileEntry 归档内单个文件资产的校验信息。
func metaPath(dir, name string) string { return filepath.Join(dir, name+".meta.json") }

func writeMeta(dir string, meta *Meta) error {
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(metaPath(dir, meta.Name), b, 0o640)
}

func readMeta(dir, name string) (*Meta, error) {
	b, err := os.ReadFile(metaPath(dir, name))
	if err != nil {
		return nil, fmt.Errorf("备份元信息不存在")
	}
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("备份元信息损坏: %w", err)
	}
	return &m, nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func mustFileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// decompressToTemp 把单个备份文件还原成可直接读取的原始文件（旧格式兼容）。
func decompressToTemp(p string, compressed bool) (string, func(), error) {
	f, err := os.Open(p)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	tmp, err := os.CreateTemp("", "tenon-restore-*.db")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() {
		_ = os.Remove(tmp.Name())
		_ = os.Remove(tmp.Name() + "-wal")
		_ = os.Remove(tmp.Name() + "-shm")
	}
	var r io.Reader = f
	if compressed {
		gz, err := gzip.NewReader(f)
		if err != nil {
			tmp.Close()
			cleanup()
			return "", nil, err
		}
		defer gz.Close()
		r = gz
	}
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		cleanup()
		return "", nil, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return tmp.Name(), cleanup, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// inspectSQLite 校验 SQLite 备份并列出表与用户数。
func inspectSQLite(path string, compressed bool) ([]string, int64, error) {
	realPath, cleanup, err := decompressToTemp(path, compressed)
	if err != nil {
		return nil, 0, err
	}
	defer cleanup()
	db, err := gorm.Open(sqlite.Open(realPath), &gorm.Config{})
	if err != nil {
		return nil, 0, err
	}
	if sqlDB, e := db.DB(); e == nil {
		defer sqlDB.Close()
	}
	var status string
	if err := db.Raw("PRAGMA integrity_check").Scan(&status).Error; err != nil {
		return nil, 0, err
	}
	if status != "ok" {
		return nil, 0, fmt.Errorf("integrity_check=%s", status)
	}
	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name").
		Scan(&tables).Error; err != nil {
		return nil, 0, err
	}
	var users int64
	if slices.Contains(tables, "sys_user") {
		_ = db.Raw("SELECT COUNT(*) FROM sys_user").Scan(&users).Error
	}
	return tables, users, nil
}

func randomSuffix(n int) string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	v := time.Now().UnixNano()
	for i := range b {
		b[i] = chars[int(v%int64(len(chars)))]
		v = v/int64(len(chars)) + int64(i)*31
	}
	return string(b)
}

func splitHostPort(addr string) (string, string, error) {
	if addr == "" {
		return "127.0.0.1", "3306", nil
	}
	if i := strings.LastIndexByte(addr, ':'); i >= 0 {
		return addr[:i], addr[i+1:], nil
	}
	return addr, "3306", nil
}

func parsePGDSN(dsn string) (host, port, user, password, dbname string, err error) {
	host, port = "127.0.0.1", "5432"
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, e := url.Parse(dsn)
		if e != nil {
			return "", "", "", "", "", fmt.Errorf("解析 PostgreSQL DSN 失败: %w", e)
		}
		host, port = u.Hostname(), u.Port()
		if port == "" {
			port = "5432"
		}
		if host == "" {
			host = "127.0.0.1"
		}
		dbname = strings.TrimPrefix(u.Path, "/")
		if u.User != nil {
			user = u.User.Username()
			password, _ = u.User.Password()
		}
	} else {
		for _, kv := range strings.Fields(dsn) {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			switch k {
			case "host":
				host = v
			case "port":
				port = v
			case "user":
				user = v
			case "password":
				password = v
			case "dbname":
				dbname = v
			}
		}
	}
	if dbname == "" || user == "" {
		return "", "", "", "", "", fmt.Errorf("PostgreSQL DSN 缺少 dbname 或 user")
	}
	return host, port, user, password, dbname, nil
}
