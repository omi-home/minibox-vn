package domain

import (
	"regexp"
	"slices"
	"strings"
)

// Assignment là một lần giao vai trò cho nhân viên kèm phạm vi áp dụng; cả hai
// danh sách rỗng nghĩa là toàn hệ thống.
type Assignment struct {
	// RoleCode là mã của vai trò được giao.
	RoleCode string
	// Farms là các mã trang trại giới hạn phạm vi.
	Farms []string
	// Warehouses là các mã kho giới hạn phạm vi.
	Warehouses []string
}

// global báo cáo phân công không giới hạn phạm vi.
func (a Assignment) global() bool {
	return len(a.Farms) == 0 && len(a.Warehouses) == 0
}

// Grant là một phân công kèm tên và tập quyền của vai trò, dùng khi hiển thị
// và khi tính quyền hiệu lực.
type Grant struct {
	Assignment
	// RoleName là tên hiển thị của vai trò.
	RoleName string
	// Permissions là tập mã quyền của vai trò.
	Permissions []string
}

// scopeCodePattern là mẫu mã phạm vi (trang trại hoặc kho).
var scopeCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// maxScopeCodes là số phạm vi khác nhau tối đa trên cả danh sách phân công
// của một nhân viên; vượt quá thì cookie phiên vượt 4096 byte.
const maxScopeCodes = 50

// ValidateAssignments kiểm tra tập phân công: không trùng vai trò, mỗi mã
// phạm vi khớp ^[a-z0-9][a-z0-9-]{0,39}$, không lặp trong cùng một danh sách,
// trên cả danh sách không quá 50 phạm vi khác nhau (mỗi cặp loại và mã tính
// một phạm vi), vai trò Chủ shop không giới hạn phạm vi. Giới hạn 50 ngăn
// cookie phiên vượt 4096 byte. Vi phạm trả ErrAssignmentInvalid.
func ValidateAssignments(assignments []Assignment) error {
	seen := make(map[string]bool, len(assignments))
	scopes := make(map[[2]string]bool)
	for _, a := range assignments {
		if seen[a.RoleCode] {
			return ErrAssignmentInvalid
		}
		seen[a.RoleCode] = true
		if a.RoleCode == OwnerRole && !a.global() {
			return ErrAssignmentInvalid
		}
		if err := validateScopeCodes(a.Farms); err != nil {
			return err
		}
		if err := validateScopeCodes(a.Warehouses); err != nil {
			return err
		}
		for _, code := range a.Farms {
			scopes[[2]string{"farm", code}] = true
		}
		for _, code := range a.Warehouses {
			scopes[[2]string{"warehouse", code}] = true
		}
	}
	if len(scopes) > maxScopeCodes {
		return ErrAssignmentInvalid
	}
	return nil
}

// validateScopeCodes kiểm tra từng mã phạm vi khớp mẫu và không lặp trong
// danh sách.
func validateScopeCodes(codes []string) error {
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		if !scopeCodePattern.MatchString(code) || seen[code] {
			return ErrAssignmentInvalid
		}
		seen[code] = true
	}
	return nil
}

// EffectivePermissions gộp quyền của các phân công theo phạm vi: không giới
// hạn ở khóa "*", từng kho ở "wh:<mã>", từng trang trại ở "farm:<mã>". Quyền
// ở mỗi khóa được gộp trùng và sắp theo danh mục Permissions().
func EffectivePermissions(grants []Grant) map[string][]string {
	out := make(map[string][]string)
	seen := make(map[string]map[string]bool)
	add := func(scope string, permissions []string) {
		if _, ok := seen[scope]; !ok {
			seen[scope] = make(map[string]bool)
		}
		for _, code := range permissions {
			if !seen[scope][code] {
				seen[scope][code] = true
				out[scope] = append(out[scope], code)
			}
		}
	}
	for _, g := range grants {
		if g.global() {
			add("*", g.Permissions)
			continue
		}
		for _, code := range g.Farms {
			add("farm:"+code, g.Permissions)
		}
		for _, code := range g.Warehouses {
			add("wh:"+code, g.Permissions)
		}
	}
	for scope := range out {
		out[scope] = orderPermissions(out[scope])
	}
	return out
}

// Covers báo cáo actor có đủ mọi quyền trong permissions ở phạm vi toàn hệ
// thống ("*") hay không; quyền chỉ có ở phạm vi giới hạn không bao giờ đạt.
func Covers(actor map[string][]string, permissions []string) bool {
	global := make(map[string]bool, len(actor["*"]))
	for _, code := range actor["*"] {
		global[code] = true
	}
	for _, code := range permissions {
		if !global[code] {
			return false
		}
	}
	return true
}

// IsOwner báo cáo trong grants có phân công Chủ shop không giới hạn phạm vi
// hay không.
func IsOwner(grants []Grant) bool {
	for _, g := range grants {
		if g.RoleCode == OwnerRole && g.global() {
			return true
		}
	}
	return false
}

// Label là nhãn phân công gồm tên vai trò và phạm vi, ví dụ "Nhân viên kho:
// kho-hn, kho-hcm" hoặc "Chủ shop: Toàn hệ thống". Mã trang trại đứng trước
// mã kho, giữ thứ tự giá trị đã lưu.
func (g Grant) Label() string {
	scope := "Toàn hệ thống"
	if !g.global() {
		scope = strings.Join(slices.Concat(g.Farms, g.Warehouses), ", ")
	}
	return g.RoleName + ": " + scope
}
