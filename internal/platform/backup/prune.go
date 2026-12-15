// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
)

// FileEntry 归档内单个文件资产的校验信息。
// PruneResult 保留策略演练/执行结果。
type PruneResult struct {
	DryRun      bool           `json:"dryRun,omitempty"`
	Keep        []string       `json:"keep"`
	Remove      []string       `json:"remove"`
	RemoveBytes int64          `json:"removeBytes"`
	Slots       map[string]int `json:"slots,omitempty"`
}

// prune 按 GFS 分档清理，永不删除最新一份。
func (s *Service) prune() error {
	plan, err := s.PrunePlan()
	if err != nil {
		return err
	}
	for _, name := range plan.Remove {
		if err := s.Delete(name); err != nil {
			return err
		}
		s.log.Info("清理过期备份", zap.String("file", name))
	}
	return nil
}

// PrunePlan 计算 GFS 保留集合与待删除集合，不改动文件。
func (s *Service) PrunePlan() (*PruneResult, error) {
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	slots := map[string]int{}
	if len(list) > 0 {
		keep[list[0].Name] = true // 最新一份必留
	}
	c := s.cfg
	limits := map[string]int{
		"hourly": c.RetainHourly, "daily": c.RetainDaily,
		"weekly": c.RetainWeekly, "monthly": c.RetainMonthly,
	}
	seen := map[string]map[string]bool{
		"hourly": {}, "daily": {}, "weekly": {}, "monthly": {},
	}
	// 每档只保留「最近 N 个槽位」，每个槽位取最新一份。List 已按时间倒序，
	// 因此先遇到的槽位即该槽位的最新备份；槽位数达到上限后该档不再选取。
	for _, f := range list { // List 已按时间倒序
		t, e := backupTime(f.Name)
		if e != nil {
			continue
		}
		buckets := map[string]string{
			"hourly":  t.Format("2006-01-02-15"),
			"daily":   t.Format("2006-01-02"),
			"monthly": t.Format("2006-01"),
		}
		y, w := t.ISOWeek()
		buckets["weekly"] = fmt.Sprintf("%04d-W%02d", y, w)
		for _, k := range []string{"hourly", "daily", "weekly", "monthly"} {
			if limits[k] <= 0 || slots[k] >= limits[k] || seen[k][buckets[k]] {
				continue
			}
			seen[k][buckets[k]] = true
			slots[k]++
			keep[f.Name] = true
		}
	}
	// 旧 retain 作为「最近 N 份」兜底
	if c.Retain > 0 {
		for i := 0; i < len(list) && i < c.Retain; i++ {
			keep[list[i].Name] = true
		}
	}
	res := &PruneResult{Keep: []string{}, Remove: []string{}, Slots: slots}
	for _, f := range list {
		if keep[f.Name] {
			res.Keep = append(res.Keep, f.Name)
		} else {
			res.Remove = append(res.Remove, f.Name)
			res.RemoveBytes += f.Size
		}
	}
	return res, nil
}

// PruneDryRun 保留策略演练，不删除任何文件。
func (s *Service) PruneDryRun() (*PruneResult, error) {
	plan, err := s.PrunePlan()
	if err != nil {
		return nil, err
	}
	plan.DryRun = true
	return plan, nil
}

func backupTime(name string) (time.Time, error) {
	parts := strings.Split(name, "-")
	for _, p := range parts {
		if len(p) == 15 && !strings.Contains(p, "T") {
			if t, e := time.ParseInLocation("20060102-150405", p, time.Local); e == nil {
				return t, nil
			}
		}
	}
	// 形如 tenon-sqlite-20261122-221900.tar.gz
	if i := strings.Index(name, "-20"); i > 0 {
		rest := name[i+1:]
		if len(rest) >= 15 {
			if t, e := time.ParseInLocation("20060102-150405", rest[:15], time.Local); e == nil {
				return t, nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("无法从文件名解析备份时间: %s", name)
}

// ---- 辅助函数 ----

func isBackupName(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "pre-restore-") {
		return false
	}
	if !strings.HasPrefix(name, "tenon-") {
		return false
	}
	return strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".db.gz") ||
		strings.HasSuffix(name, ".sql") || strings.HasSuffix(name, ".sql.gz") ||
		strings.HasSuffix(name, ".tar") || strings.HasSuffix(name, ".tar.gz")
}

func driverFromName(name string) string {
	switch {
	case strings.Contains(name, "sqlite"):
		return "sqlite"
	case strings.Contains(name, "mysql"):
		return "mysql"
	case strings.Contains(name, "postgres"):
		return "postgres"
	default:
		return "unknown"
	}
}

func validName(name string) error {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("备份文件名非法")
	}
	if !isBackupName(name) {
		return fmt.Errorf("不是有效的备份文件")
	}
	return nil
}
