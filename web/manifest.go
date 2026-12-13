package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
)

// ErrManifestMissing 表示嵌入的前端产物里没有 modules.json。
//
// 这只应出现在 `pnpm dev` / 未按 make 流程构建的目录里；正式产物必须带清单，
// 否则启动自检无法判断"前端页面集合 == 后端模块集合"。
var ErrManifestMissing = errors.New("前端产物缺少 modules.json")

// manifestPath 与 Vite 插件 module-filter 的 emit 文件名保持一致。
const manifestPath = "dist/modules.json"

// Manifest 是前端产物自报的模块清单。
//
// Product 为空表示全量构建（`make web`），此时只校验模块集合；非空表示按
// 某个发行版裁剪，启动时还会校验产品名，防止 A 产品的二进制嵌入 B 产品的页面。
type Manifest struct {
	Product string   `json:"product"`
	Modules []string `json:"modules"`
}

// ReadManifest 读取嵌入的前端模块清单。
func ReadManifest() (Manifest, error) {
	data, err := FS.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Manifest{}, ErrManifestMissing
		}
		return Manifest{}, fmt.Errorf("读取 %s: %w", manifestPath, err)
	}
	return ParseManifest(data)
}

// ParseManifest 解析清单内容。独立出来是为了让单测能构造空、坏 JSON、缺字段等输入，
// 不必为了测解析去改嵌入产物。
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("解析 %s: %w", manifestPath, err)
	}
	return m, nil
}
