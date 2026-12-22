package auth

import "mma/internal/store"

// PasswordChangeFields extracts old/new password from a change-password request map.
// new_password is accepted as an alias for new.
func PasswordChangeFields(req map[string]any) (oldPW, newPW string) {
	oldPW = store.PyStr(req["old"])
	newPW = store.PyStr(req["new"])
	if newPW == "" {
		newPW = store.PyStr(req["new_password"])
	}
	return oldPW, newPW
}

// ValidatePasswordChange enforces the change-password rules and returns a
// user-facing message; an empty message means valid.
func ValidatePasswordChange(oldPW, newPW string) string {
	if oldPW == "" || len(newPW) < 8 {
		return "新密码至少 8 位"
	}
	if newPW == oldPW {
		return "新密码不能与旧密码相同"
	}
	return ""
}
