package auth

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// avatarMaxBytes 头像大小上限。比通用上传限制严格，避免把大图塞进用户表与外链。
const avatarMaxBytes = 2 << 20

// avatarExtByMime 只接受位图；SVG 可携带脚本，不允许作为头像上传。
var avatarExtByMime = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/gif":  ".gif",
	"image/webp": ".webp",
	"image/bmp":  ".bmp",
}

// UploadAvatar 校验并保存头像，更新当前用户的 avatar 字段。
// 先按文件内容嗅探真实类型，不信任扩展名与请求头。
func (s *Service) UploadAvatar(ctx context.Context, userID string, fh *multipart.FileHeader) (string, error) {
	if !s.profileEditable(ctx).Avatar {
		return "", errs.Forbidden("当前不允许修改头像")
	}
	if fh == nil {
		return "", errs.BadRequest("请选择要上传的头像")
	}
	if fh.Size > avatarMaxBytes {
		return "", errs.BadRequest("头像图片不能超过 2MB")
	}
	if s.storage == nil {
		return "", errs.Internal("文件存储未初始化")
	}
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
	default:
		return "", errs.BadRequest("头像仅支持 JPG/PNG/GIF/WebP/BMP 图片")
	}

	src, err := fh.Open()
	if err != nil {
		return "", errs.Internal("读取上传文件失败")
	}
	defer src.Close()
	data, err := io.ReadAll(io.LimitReader(src, avatarMaxBytes+1))
	if err != nil {
		return "", errs.Internal("读取上传文件失败")
	}
	if len(data) > avatarMaxBytes {
		return "", errs.BadRequest("头像图片不能超过 2MB")
	}
	if len(data) == 0 {
		return "", errs.BadRequest("头像文件为空")
	}
	contentType := http.DetectContentType(data)
	canonicalExt, ok := avatarExtByMime[contentType]
	if !ok {
		return "", errs.BadRequest("头像文件不是有效图片")
	}

	key := "avatars/" + userID + "/" + idgen.Next() + canonicalExt
	url, err := s.storage.Put(ctx, key, bytes.NewReader(data), int64(len(data)), contentType)
	if err != nil {
		return "", errs.Internal("保存头像失败")
	}
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Update("avatar", url).Error; err != nil {
		_ = s.storage.Delete(ctx, key)
		return "", err
	}
	return url, nil
}
