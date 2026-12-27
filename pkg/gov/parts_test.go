package gov

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClientRequestsPartsAndStripsEncryptedLocalSnapshot(t *testing.T) {
	var gotParts string
	payload, _ := json.Marshal(ConfigPayload{
		Rev: 1, Namespace: "demo",
		Items: map[string]ConfigItem{
			"public":    {Value: "visible", Type: "string"},
			"encrypted": {Value: "super-secret", Type: "string", Encrypted: true},
		},
	})
	snap := Snapshot{GlobalRev: 1, Parts: map[string]Part{
		PartConfigPrefix + "demo": {Rev: 1, Checksum: Checksum(payload), Payload: payload},
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotParts = r.URL.Query().Get("parts")
		_ = json.NewEncoder(w).Encode(snap)
	}))
	defer srv.Close()
	file := t.TempDir() + "/snapshot.json"
	applied := make(chan struct{}, 1)
	c := NewClient(ClientConfig{
		BaseURL: srv.URL, SnapshotFile: file, Parts: []string{PartRoute, PartRegistry},
		OnApply: func(*Snapshot) {
			select {
			case applied <- struct{}{}:
			default:
			}
		},
	})
	if err := c.Sync(); err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	if gotParts != "route,registry" {
		t.Fatalf("应按配置请求分区，实际 %q", gotParts)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("本地快照未写入: %v", err)
	}
	if strings.Contains(string(raw), "super-secret") {
		t.Fatalf("本地快照不应包含加密项明文: %s", raw)
	}
	if !strings.Contains(string(raw), "visible") {
		t.Fatalf("本地快照应保留非加密项: %s", raw)
	}
	// 本地快照必须仍能通过校验加载。
	dead := NewClient(ClientConfig{BaseURL: "http://127.0.0.1:1", SnapshotFile: file, PollInterval: time.Hour})
	if snap := dead.Snapshot(); snap == nil {
		// Start 会加载本地文件；这里只验证磁盘内容可解码且校验和一致。
		var s Snapshot
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if err := verify(&s); err != nil {
			t.Fatalf("落盘快照校验失败: %v", err)
		}
	}
}
