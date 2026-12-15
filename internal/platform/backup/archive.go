// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FileEntry 归档内单个文件资产的校验信息。
// packBackup 把数据库快照与文件资产打包成 tar（可选 gzip）。
func packBackup(dbFile, final string, compress bool, dbName string, entries []FileEntry, root string) (string, int64, error) {
	out, err := os.OpenFile(final, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", 0, err
	}
	var w io.Writer = out
	var gz *gzip.Writer
	if compress {
		gz = gzip.NewWriter(out)
		w = gz
	}
	tw := tar.NewWriter(w)
	addFile := func(headerName, src string) error {
		f, e := os.Open(src)
		if e != nil {
			return e
		}
		defer f.Close()
		info, e := f.Stat()
		if e != nil {
			return e
		}
		if e := tw.WriteHeader(&tar.Header{
			Name: headerName, Mode: 0o640, Size: info.Size(),
			ModTime: info.ModTime(), Typeflag: tar.TypeReg,
		}); e != nil {
			return e
		}
		_, e = io.Copy(tw, f)
		return e
	}
	if err := addFile(dbName, dbFile); err != nil {
		tw.Close()
		if gz != nil {
			gz.Close()
		}
		out.Close()
		os.Remove(final)
		return "", 0, err
	}
	// 归档内清单，便于脱离 .meta.json 也能自检
	manifest := struct {
		Database string      `json:"database"`
		Files    []FileEntry `json:"files"`
	}{Database: dbName, Files: entries}
	if mb, e := json.Marshal(manifest); e == nil {
		_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o640,
			Size: int64(len(mb)), ModTime: time.Now(), Typeflag: tar.TypeReg})
		_, _ = tw.Write(mb)
	}
	for _, entry := range entries {
		src := filepath.Join(root, filepath.FromSlash(entry.Path))
		if e := addFile("files/"+entry.Path, src); e != nil {
			tw.Close()
			if gz != nil {
				gz.Close()
			}
			out.Close()
			os.Remove(final)
			return "", 0, fmt.Errorf("打包文件资产 %s 失败: %w", entry.Path, e)
		}
	}
	if err := tw.Close(); err != nil {
		return "", 0, err
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			return "", 0, err
		}
	}
	if err := out.Sync(); err != nil {
		return "", 0, err
	}
	if err := out.Close(); err != nil {
		return "", 0, err
	}
	st, err := os.Stat(final)
	if err != nil {
		return "", 0, err
	}
	sum, err := fileSHA256(final)
	if err != nil {
		return "", 0, err
	}
	return sum, st.Size(), nil
}

// archive 解包结果：dir 为临时根目录，dbPath 为数据库快照，filesDir 为文件资产目录（可能为空）。
type archive struct {
	dir      string
	dbPath   string
	filesDir string
	cleanup  func()
}

// openArchive 打开备份；新格式 tar 解包，旧格式纯 db/sql 回退到临时文件。
func openArchive(p string) (*archive, error) {
	name := strings.ToLower(p)
	if !strings.HasSuffix(name, ".tar") && !strings.HasSuffix(name, ".tar.gz") {
		dbPath, cleanup, err := decompressToTemp(p, strings.HasSuffix(name, ".gz"))
		if err != nil {
			return nil, err
		}
		return &archive{dbPath: dbPath, cleanup: cleanup}, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	var gz *gzip.Reader
	if strings.HasSuffix(name, ".gz") {
		gz, err = gzip.NewReader(f)
		if err != nil {
			return nil, fmt.Errorf("备份解压失败: %w", err)
		}
		defer gz.Close()
		r = gz
	}
	dir, err := os.MkdirTemp("", "tenon-archive-*")
	if err != nil {
		return nil, err
	}
	a := &archive{dir: dir, cleanup: func() { _ = os.RemoveAll(dir) }}
	tr := tar.NewReader(r)
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			a.cleanup()
			return nil, fmt.Errorf("读取备份归档失败: %w", e)
		}
		clean := filepath.Clean(h.Name)
		if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			a.cleanup()
			return nil, fmt.Errorf("备份归档包含非法路径: %s", h.Name)
		}
		target := filepath.Join(dir, clean)
		if h.Typeflag == tar.TypeDir {
			_ = os.MkdirAll(target, 0o750)
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if e := os.MkdirAll(filepath.Dir(target), 0o750); e != nil {
			a.cleanup()
			return nil, e
		}
		out, e := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
		if e != nil {
			a.cleanup()
			return nil, e
		}
		_, e = io.Copy(out, tr)
		if ce := out.Close(); e == nil {
			e = ce
		}
		if e != nil {
			a.cleanup()
			return nil, e
		}
	}
	for _, cand := range []string{"database.db", "database.sql"} {
		if _, e := os.Stat(filepath.Join(dir, cand)); e == nil {
			a.dbPath = filepath.Join(dir, cand)
			break
		}
	}
	if a.dbPath == "" {
		a.cleanup()
		return nil, fmt.Errorf("备份归档缺少 database.db / database.sql")
	}
	filesDir := filepath.Join(dir, "files")
	if st, e := os.Stat(filesDir); e == nil && st.IsDir() {
		a.filesDir = filesDir
	}
	return a, nil
}
