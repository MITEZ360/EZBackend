// Package backup 提供数据库与文件资产的备份、恢复、校验与保留策略。
//
// 放在 platform 而不是某个业务模块：备份是任何发行版都要有的底座能力，
// 运维子命令（tenon backup / restore）在精简发行版里也必须可用。
package backup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// FileEntry 归档内单个文件资产的校验信息。
func (s *Service) dumpSQLite(ctx context.Context, tmp string) error {
	_ = os.Remove(tmp)
	quoted := strings.ReplaceAll(tmp, "'", "''")
	if err := s.db.WithContext(ctx).Exec(fmt.Sprintf("VACUUM INTO '%s'", quoted)).Error; err != nil {
		return fmt.Errorf("SQLite 在线备份失败: %w", err)
	}
	return nil
}

func (s *Service) dumpMySQL(ctx context.Context, tmp string) error {
	cfg, err := mysql.ParseDSN(s.dbCfg.DSN)
	if err != nil {
		return fmt.Errorf("解析 MySQL DSN 失败: %w", err)
	}
	args := []string{"--single-transaction", "--routines", "--triggers",
		"--default-character-set=utf8mb4", "--skip-column-statistics"}
	host, port := "127.0.0.1", "3306"
	if cfg.Net == "unix" {
		args = append(args, "--socket", cfg.Addr)
	} else {
		if h, p, e := splitHostPort(cfg.Addr); e == nil {
			host, port = h, p
		}
		args = append(args, "--host", host, "--port", port)
	}
	args = append(args, "--user", cfg.User, cfg.DBName)
	cmd := exec.CommandContext(ctx, s.cfg.MySQLDump, args...)
	cmd.Env = append(os.Environ(), "MYSQL_PWD="+cfg.Passwd)
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd.Stdout = f
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mysqldump 执行失败: %w: %s", err, stderr.String())
	}
	return nil
}

func (s *Service) dumpPostgres(ctx context.Context, tmp string) error {
	host, port, user, password, dbname, err := parsePGDSN(s.dbCfg.DSN)
	if err != nil {
		return err
	}
	args := []string{"--no-owner", "--no-privileges", "--clean", "--if-exists",
		"--host", host, "--port", port, "--username", user, "--dbname", dbname}
	cmd := exec.CommandContext(ctx, s.cfg.PGDump, args...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd.Stdout = f
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pg_dump 执行失败: %w: %s", err, stderr.String())
	}
	return nil
}
