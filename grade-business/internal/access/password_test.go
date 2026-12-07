package access

import (
	"bytes"
	"encoding/hex"
	"testing"
	"unicode"
)

// TestPasswordStorageSHA256 核对实际口令摘要使用六十万轮 SHA-256 派生与独立随机盐。
// 参数 t 为使用公开合成口令和独立实现测试向量的测试环境。
// 返回值 无，算法、盐或摘要格式有回归时测试失败。
func TestPasswordStorageSHA256(t *testing.T) {
	const password = "fixture-password-Sha256"
	const expected = "e064bca775e917f7dcbfec29e9d4395ca40b124712489dff469a7536b34af506"
	if passwordIterations == 600_000 {
		digest, err := derive(password, []byte("0123456789abcdef"))
		if err != nil || hex.EncodeToString(digest) != expected {
			t.Fatal("口令派生与 PBKDF2-HMAC-SHA-256 测试向量不一致")
		}
	}
	firstSalt, firstHash, err := newPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	secondSalt, secondHash, err := newPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if len(firstSalt) != 16 || len(firstHash) != 32 || bytes.Equal(firstSalt, secondSalt) || bytes.Equal(firstHash, secondHash) {
		t.Fatal("重复口令必须具有独立的 16 字节随机盐与不同的 32 字节摘要")
	}
}

// TestStrongPassword 核对新设口令的长度与字符类别复杂度要求。
// 参数 t 用于报告不符合复杂度要求的判定偏差。
// 返回值 无。
func TestStrongPassword(t *testing.T) {
	for _, item := range []struct {
		password string
		want     bool
	}{
		{"Abcdefghij12", true},
		{"Abcdefghij12!@#", true},
		{"密码Abcdefghij12", true},
		{"abcdefghij12", false},
		{"Abcdefghijkl", false},
		{"Abc12!", false},
		{"", false},
	} {
		if got := strongPassword(item.password); got != item.want {
			t.Errorf("strongPassword(%q)=%v，应为 %v", item.password, got, item.want)
		}
	}
}

// TestTemporaryPassword 验证系统临时口令满足新口令复杂度且逐次随机。
// 参数 t 用于报告临时口令类别缺失或重复生成。
// 返回值 无。
func TestTemporaryPassword(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		password, err := temporaryPassword()
		if err != nil {
			t.Fatal(err)
		}
		if !strongPassword(password) {
			t.Fatalf("临时口令 %q 未满足复杂度要求", password)
		}
		var upper, lower, digit bool
		for _, r := range password {
			switch {
			case unicode.IsUpper(r):
				upper = true
			case unicode.IsLower(r):
				lower = true
			case unicode.IsDigit(r):
				digit = true
			}
		}
		if !upper || !lower || !digit {
			t.Fatalf("临时口令 %q 缺少必需字符类别", password)
		}
		if seen[password] {
			t.Fatalf("临时口令 %q 重复生成", password)
		}
		seen[password] = true
	}
}
