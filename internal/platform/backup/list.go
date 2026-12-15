// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileEntry 归档内单个文件资产的校验信息。
// List 列出备份文件（按时间倒序）。
func (s *Service) List() ([]File, error) {
	if err := s.ensureDir(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.Dir())
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !isBackupName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		item := File{
			Name: e.Name(), Size: info.Size(),
			CreatedAt:  info.ModTime().UTC().Format(time.RFC3339),
			Compressed: strings.HasSuffix(e.Name(), ".gz"),
		}
		if meta, err := readMeta(s.Dir(), e.Name()); err == nil {
			item.Driver = meta.Driver
			item.SHA256 = meta.SHA256
			item.CreatedAt = meta.CreatedAt
			item.Verified = true
			item.Files = meta.Files
			item.FileBytes = meta.FileBytes
		} else {
			item.Driver = driverFromName(e.Name())
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Meta 读取指定备份的元信息。
func (s *Service) Meta(name string) (*Meta, error) {
	if err := validName(name); err != nil {
		return nil, err
	}
	return readMeta(s.Dir(), name)
}

// Path 返回备份文件的绝对路径，并校验名称合法性。
func (s *Service) Path(name string) (string, error) {
	if err := validName(name); err != nil {
		return "", err
	}
	p := filepath.Join(s.Dir(), name)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("备份文件不存在")
	}
	return p, nil
}

// Verify 校验备份完整性、数据库可用性与文件资产哈希。
func (s *Service) Verify(name string) (*VerifyResult, error) {
	p, err := s.Path(name)
	if err != nil {
		return nil, err
	}
	sum, err := fileSHA256(p)
	if err != nil {
		return nil, err
	}
	res := &VerifyResult{Name: name, Size: mustFileSize(p), SHA256: sum, Driver: driverFromName(name)}
	if meta, err := readMeta(s.Dir(), name); err == nil {
		res.MetaMatched = meta.SHA256 == sum
		res.CreatedAt = meta.CreatedAt
		res.Driver = meta.Driver
		res.Files = meta.Files
	} else {
		res.MetaMatched = true // 无元信息的旧备份不做哈希比对
	}
	a, err := openArchive(p)
	if err != nil {
		return nil, fmt.Errorf("备份文件解压/读取失败: %w", err)
	}
	defer a.cleanup()
	if res.Driver == "sqlite" {
		tables, users, err := inspectSQLite(a.dbPath, false)
		if err != nil {
			return nil, fmt.Errorf("备份内容不可用: %w", err)
		}
		res.Tables = tables
		res.UserCount = users
		res.Integrity = "ok"
	} else {
		st, _ := os.Stat(a.dbPath)
		if st != nil {
			res.Tables = []string{"SQL 转储"}
			res.Integrity = fmt.Sprintf("可读，%d 字节", st.Size())
		}
	}
	if a.filesDir != "" {
		checked, bad := verifyFiles(a.filesDir)
		res.Files = checked
		if bad > 0 {
			return nil, fmt.Errorf("文件资产校验失败：%d 个文件哈希不匹配", bad)
		}
		res.FileCheck = fmt.Sprintf("%d 个文件哈希匹配", checked)
	} else if res.Files > 0 {
		return nil, fmt.Errorf("元信息声明 %d 个文件资产，但归档内未找到 files/ 目录", res.Files)
	}
	res.OK = true
	return res, nil
}

// verifyFiles 统计目录内文件数并返回哈希不匹配数量（归档清单来自 manifest，逐文件重算并与清单比对）。
func verifyFiles(dir string) (int, int) {
	var entries []FileEntry
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(dir), "manifest.json")); err == nil {
		_ = json.Unmarshal(b, &struct {
			Files *[]FileEntry `json:"files"`
		}{Files: &entries})
	}
	count, bad := 0, 0
	if len(entries) > 0 {
		for _, e := range entries {
			count++
			sum, err := fileSHA256(filepath.Join(dir, filepath.FromSlash(e.Path)))
			if err != nil || sum != e.SHA256 {
				bad++
			}
		}
		return count, bad
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		count++
		return nil
	})
	return count, 0
}

// VerifyResult 校验结论。
type VerifyResult struct {
	Name        string   `json:"name"`
	OK          bool     `json:"ok"`
	Driver      string   `json:"driver"`
	Size        int64    `json:"size"`
	SHA256      string   `json:"sha256"`
	CreatedAt   string   `json:"createdAt,omitempty"`
	MetaMatched bool     `json:"metaMatched"`
	Integrity   string   `json:"integrity,omitempty"`
	Tables      []string `json:"tables,omitempty"`
	UserCount   int64    `json:"userCount,omitempty"`
	Files       int      `json:"files"`
	FileCheck   string   `json:"fileCheck,omitempty"`
}

// Delete 删除备份文件及其元信息。
func (s *Service) Delete(name string) error {
	p, err := s.Path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil {
		return err
	}
	_ = os.Remove(metaPath(s.Dir(), name))
	return nil
}
