package mailer

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

func TestDisabledWhenNoHost(t *testing.T) {
	m, err := New(config.Mail{}, zap.NewNop())
	if err != nil {
		t.Fatalf("未配置 host 不应报错: %v", err)
	}
	if m != nil {
		t.Fatal("未配置 host 时应返回 nil，不创建实例")
	}
	// 显式关闭
	off := false
	m, _ = New(config.Mail{Enabled: &off, Host: "smtp.example.com"}, zap.NewNop())
	if m != nil {
		t.Fatal("enabled=false 时应关闭")
	}
}

func TestNewDefaults(t *testing.T) {
	// 默认端口 587、发件人缺省规则、TLS 模式由端口决定
	m, err := New(config.Mail{Host: "smtp.example.com", Username: "ops@example.com"}, nil)
	if err != nil || m == nil {
		t.Fatalf("配置 host 后应创建实例: %v", err)
	}
	sm, ok := m.(*smtpMailer)
	if !ok {
		t.Fatalf("应返回 *smtpMailer，实际 %T", m)
	}
	if sm.port != 587 || sm.from != "ops@example.com" {
		t.Fatalf("默认端口/发件人错误: %+v", sm)
	}
	if m.Kind() != "smtp" || m.Close() != nil {
		t.Fatalf("Kind/Close 行为异常: kind=%s", m.Kind())
	}

	m2, _ := New(config.Mail{Host: "smtp.example.com", Username: "ops", TLS: true}, nil)
	sm2 := m2.(*smtpMailer)
	if sm2.from != "noreply@smtp.example.com" {
		t.Fatalf("用户名非邮箱时发件人应回退 noreply@host，实际 %q", sm2.from)
	}
	if sm2.implicitTLS {
		t.Fatal("587 端口 TLS 应走 STARTTLS，不是隐式 TLS")
	}

	m3, _ := New(config.Mail{Host: "smtp.example.com", TLS: true, Port: 465, From: "me@x.com"}, nil)
	sm3 := m3.(*smtpMailer)
	if !sm3.implicitTLS || sm3.from != "me@x.com" {
		t.Fatalf("465+TLS 应为隐式 TLS 且保留显式 from: %+v", sm3)
	}
}

func TestCompact(t *testing.T) {
	got := compact([]string{" a@x.com ", "", "  ", "b@x.com"})
	if len(got) != 2 || got[0] != "a@x.com" || got[1] != "b@x.com" {
		t.Fatalf("收件人清理结果错误: %v", got)
	}
}

func TestBuildMIME(t *testing.T) {
	m := &smtpMailer{from: "from@x.com"}
	long := strings.Repeat("这是一段较长的中文邮件正文，用来触发 base64 折行。", 6)
	msg := string(m.build([]string{"a@x.com", "b@x.com"}, "测试主题", long))

	head, body, ok := strings.Cut(msg, "\r\n\r\n")
	if !ok {
		t.Fatalf("邮件缺少头体分隔: %q", msg)
	}
	for _, want := range []string{
		"From: from@x.com", "To: a@x.com, b@x.com",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: base64",
	} {
		if !strings.Contains(head, want) {
			t.Fatalf("邮件头缺少 %q:\n%s", want, head)
		}
	}
	if strings.Contains(head, "测试主题") || !strings.Contains(head, "=?utf-8?") {
		t.Fatalf("非 ASCII 主题应做 MIME 编码: %s", head)
	}
	// 正文每行不超 76 字符，去掉折行后可解码回原文
	var b64 strings.Builder
	for _, line := range strings.Split(body, "\r\n") {
		if line == "" {
			continue
		}
		if len(line) > 76 {
			t.Fatalf("base64 行超过 76 字符: %d", len(line))
		}
		b64.WriteString(line)
	}
	raw, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil {
		t.Fatalf("正文不是合法 base64: %v", err)
	}
	if string(raw) != long {
		t.Fatalf("正文解码后与原文不一致: %q", string(raw))
	}
}

func TestSendRejectsEmptyRecipients(t *testing.T) {
	m := &smtpMailer{host: "127.0.0.1", port: 1, from: "from@x.com"}
	err := m.Send(context.Background(), []string{" ", ""}, "s", "b")
	if err == nil || !strings.Contains(err.Error(), "收件人为空") {
		t.Fatalf("空收件人应直接失败且不建连，实际: %v", err)
	}
}

func TestSendToLocalSMTP(t *testing.T) {
	srv := newFakeSMTP(t)
	defer srv.Close()
	host, port := srv.hostPort(t)

	m := &smtpMailer{host: host, port: port, from: "from@x.com", useTLS: true}
	body := strings.Repeat("告警内容\n", 10)
	if err := m.Send(context.Background(), []string{"a@x.com", " b@x.com ", ""}, "告警", body); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	msgs := srv.messages()
	if len(msgs) != 1 {
		t.Fatalf("服务端应收到 1 封邮件，实际 %d", len(msgs))
	}
	head, rawBody, _ := strings.Cut(msgs[0], "\r\n\r\n")
	if !strings.Contains(head, "To: a@x.com, b@x.com") {
		t.Fatalf("收件人应去空白后发送: %s", head)
	}
	dec := strings.NewReplacer("\r\n", "")
	decoded, err := base64.StdEncoding.DecodeString(dec.Replace(rawBody))
	if err != nil || string(decoded) != body {
		t.Fatalf("收到的正文不符: err=%v body=%q", err, string(decoded))
	}

	if err := m.Health(context.Background()); err != nil {
		t.Fatalf("服务在线时健康检查应通过: %v", err)
	}

	// 收件人被拒：返回明确错误而不是静默成功
	srv.setRejectRcpt(true)
	if err := m.Send(context.Background(), []string{"bad@x.com"}, "s", "b"); err == nil ||
		!strings.Contains(err.Error(), "设置收件人") {
		t.Fatalf("RCPT 被拒应返回设置收件人失败，实际: %v", err)
	}
}

func TestSendAndHealthFailWhenServerDown(t *testing.T) {
	srv := newFakeSMTP(t)
	host, port := srv.hostPort(t)
	srv.Close()

	m := &smtpMailer{host: host, port: port, from: "from@x.com"}
	if err := m.Send(context.Background(), []string{"a@x.com"}, "s", "b"); err == nil {
		t.Fatal("服务未监听时发送应失败")
	} else if !strings.Contains(err.Error(), "连接 SMTP 失败") {
		t.Fatalf("错误信息应指出连接失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Health(ctx); err == nil {
		t.Fatal("服务未监听时健康检查应失败")
	}
}

// ---- 测试内最小 SMTP 桩：只走本地回环，不连外部世界 ----

type fakeSMTP struct {
	ln         net.Listener
	mu         sync.Mutex
	rejectRcpt bool
	msgs       []string
	wg         sync.WaitGroup
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动本地 SMTP 桩失败: %v", err)
	}
	f := &fakeSMTP{ln: ln}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			f.wg.Add(1)
			go func() {
				defer f.wg.Done()
				f.serve(conn)
			}()
		}
	}()
	return f
}

func (f *fakeSMTP) hostPort(t *testing.T) (string, int) {
	t.Helper()
	host, p, err := net.SplitHostPort(f.ln.Addr().String())
	if err != nil {
		t.Fatalf("解析监听地址失败: %v", err)
	}
	var port int
	if _, err := fmt.Sscanf(p, "%d", &port); err != nil {
		t.Fatalf("解析端口失败: %v", err)
	}
	return host, port
}

func (f *fakeSMTP) setRejectRcpt(v bool) {
	f.mu.Lock()
	f.rejectRcpt = v
	f.mu.Unlock()
}

func (f *fakeSMTP) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.msgs...)
}

func (f *fakeSMTP) Close() {
	_ = f.ln.Close()
	f.wg.Wait()
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer conn.Close()
	tp := textproto.NewConn(conn)
	_ = tp.PrintfLine("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		cmd := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			_ = tp.PrintfLine("250-fake")
			_ = tp.PrintfLine("250 OK")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			_ = tp.PrintfLine("250 OK")
		case strings.HasPrefix(cmd, "RCPT TO"):
			f.mu.Lock()
			reject := f.rejectRcpt
			f.mu.Unlock()
			if reject {
				_ = tp.PrintfLine("550 no such user")
			} else {
				_ = tp.PrintfLine("250 OK")
			}
		case cmd == "DATA":
			_ = tp.PrintfLine("354 go ahead")
			var b strings.Builder
			r := bufio.NewReader(conn)
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, b.String())
			f.mu.Unlock()
			_ = tp.PrintfLine("250 queued")
		case cmd == "QUIT":
			_ = tp.PrintfLine("221 bye")
			return
		default:
			_ = tp.PrintfLine("250 OK")
		}
	}
}

// TestMockProvider mock 方式不需要 host，转发成功但只写日志；
// 与 sms.provider=mock 同一约定，供本地联调邮箱验证码。
func TestMockProvider(t *testing.T) {
	m, err := New(config.Mail{Provider: "mock"}, zap.NewNop())
	if err != nil || m == nil {
		t.Fatalf("mock 方式应创建实例: %v", err)
	}
	if m.Kind() != "mock" {
		t.Fatalf("Kind 应为 mock，实际 %s", m.Kind())
	}
	if err := m.Send(context.Background(), []string{"a@example.com"}, "主题", "正文"); err != nil {
		t.Fatalf("mock 发送不应失败: %v", err)
	}
	if err := m.Health(context.Background()); err != nil || m.Close() != nil {
		t.Fatalf("mock Health/Close 应正常: %v", err)
	}
	off := false
	if m2, _ := New(config.Mail{Provider: "mock", Enabled: &off}, zap.NewNop()); m2 != nil {
		t.Fatal("enabled=false 时 mock 也应关闭")
	}
}
