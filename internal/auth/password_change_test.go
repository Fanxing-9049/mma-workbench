package auth

import "testing"

func TestPasswordChangeFields(t *testing.T) {
	o, n := PasswordChangeFields(map[string]any{"old": "a", "new": "bbbbbbbb"})
	if o != "a" || n != "bbbbbbbb" {
		t.Fatalf("fields=%q %q", o, n)
	}
	o, n = PasswordChangeFields(map[string]any{"old": "a", "new_password": "cccccccc"})
	if o != "a" || n != "cccccccc" {
		t.Fatalf("alias fields=%q %q", o, n)
	}
	_, n = PasswordChangeFields(map[string]any{"new": "x", "new_password": "y"})
	if n != "x" {
		t.Fatalf("precedence=%q", n)
	}
}

func TestValidatePasswordChange(t *testing.T) {
	if msg := ValidatePasswordChange("", "12345678"); msg != "新密码至少 8 位" {
		t.Fatalf("empty old msg=%q", msg)
	}
	if msg := ValidatePasswordChange("old", "1234567"); msg != "新密码至少 8 位" {
		t.Fatalf("short new msg=%q", msg)
	}
	if msg := ValidatePasswordChange("samepass", "samepass"); msg != "新密码不能与旧密码相同" {
		t.Fatalf("same msg=%q", msg)
	}
	if msg := ValidatePasswordChange("oldpass1", "newpass12"); msg != "" {
		t.Fatalf("valid msg=%q", msg)
	}
}
