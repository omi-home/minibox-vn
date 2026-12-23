package domain

import (
	"time"

	"uuid"
)

// Role là vai trò nhân viên với tập mã quyền.
type Role struct {
	id          uuid.UUID
	code        string
	name        string
	description string
	limitation  string
	permissions []string
	version     int
	updatedAt   time.Time
}

// RestoreRole dựng lại vai trò từ DB, không kiểm tra quy tắc; quyền được sắp
// theo danh mục Permissions().
func RestoreRole(id uuid.UUID, code, name, description, limitation string, permissions []string, version int, updatedAt time.Time) *Role {
	return &Role{
		id: id, code: code, name: name, description: description, limitation: limitation,
		permissions: orderPermissions(permissions), version: version, updatedAt: updatedAt,
	}
}

// SetPermissions thay tập quyền bằng codes đã gộp trùng và sắp theo danh mục
// Permissions(); vai trò Chủ shop trả ErrRoleImmutable, mã ngoài danh mục trả
// ErrPermissionUnknown và không đổi gì. Danh sách rỗng hợp lệ.
func (r *Role) SetPermissions(codes []string, now time.Time) error {
	if r.code == OwnerRole {
		return ErrRoleImmutable
	}
	seen := make(map[string]bool, len(codes))
	next := make([]string, 0, len(codes))
	for _, code := range codes {
		if permissionRank(code) < 0 {
			return ErrPermissionUnknown
		}
		if !seen[code] {
			seen[code] = true
			next = append(next, code)
		}
	}
	r.permissions = orderPermissions(next)
	r.updatedAt = now
	return nil
}

// Saved đưa vai trò sang phiên bản version sau khi store lưu thành công.
func (r *Role) Saved(version int) { r.version = version }

// ID trả khóa chính.
func (r *Role) ID() uuid.UUID { return r.id }

// Code trả mã vai trò.
func (r *Role) Code() string { return r.code }

// Name trả tên vai trò.
func (r *Role) Name() string { return r.name }

// Description trả mô tả vai trò.
func (r *Role) Description() string { return r.description }

// Limitation trả giới hạn của vai trò.
func (r *Role) Limitation() string { return r.limitation }

// Permissions trả tập mã quyền, đã sắp theo danh mục.
func (r *Role) Permissions() []string {
	return append([]string(nil), r.permissions...)
}

// Version trả số phiên bản để khóa lạc quan.
func (r *Role) Version() int { return r.version }

// UpdatedAt trả thời điểm sửa gần nhất.
func (r *Role) UpdatedAt() time.Time { return r.updatedAt }
