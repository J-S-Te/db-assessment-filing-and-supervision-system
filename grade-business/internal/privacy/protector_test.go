package privacy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestStructuredPersonalValues 验证个人联系字段和数字登录标识使用加密存储及精确索引。
// 参数 t 为使用合成号码和临时密钥的测试环境。
// 返回值 无，敏感值可在密文中直读或登录查询无法复现时失败。
func TestStructuredPersonalValues(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	protector, err := NewProtector(key, bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithProtector(t.Context(), protector)
	for _, value := range []string{"13900000001", "11010119900101001X", "110101900101001"} {
		alias, envelope, err := SealIdentifier(ctx, "account.username", value)
		if err != nil || alias == value || !strings.HasPrefix(alias, "PII.") || strings.Contains(envelope, value) {
			t.Fatal("手机号或身份证号未安全存储")
		}
		if SearchIdentifier(ctx, "account.username", strings.ToLower(value)) != alias {
			t.Fatal("现有账号登录不能通过稳定索引查回")
		}
		if decoded, err := OpenIdentifier(ctx, "account.username", alias, envelope); err != nil || decoded != value {
			t.Fatal("权限校验后的原始账号值无法恢复")
		}
		if _, err := OpenIdentifier(ctx, "account.username", alias+"-other", envelope); err == nil {
			t.Fatal("接受了不匹配的账号索引")
		}
	}
	if alias, envelope, err := SealIdentifier(ctx, "account.username", "opaque-user"); err != nil || alias != "opaque-user" || envelope != "" {
		t.Fatal("普通业务账号的登录索引发生变化")
	}
	sealed, err := SealText(ctx, "implementation_reports.contact", "电话 13900000001")
	if err != nil || strings.Contains(sealed, "13900000001") {
		t.Fatal("联系字段未加密")
	}
	if _, err := OpenText(context.Background(), "implementation_reports.contact", sealed); err == nil {
		t.Fatal("未配置密钥的程序不应接受数据库密文")
	}
	if _, err := OpenText(ctx, "implementation_reports.contact", "明文联系方式"); err == nil {
		t.Fatal("加密模式不应接受历史明文")
	}
	const domain = "report_extractions.fields.original"
	for _, text := range []string{"手机号＋８６ １３９－００００－０００１", "身份证：11010119900101001X", "联系 139 0000 0001"} {
		stored, err := SealNumberText(ctx, domain, text)
		if err != nil || !strings.HasPrefix(stored, "pii:v1:") {
			t.Fatal("报告提取文本中的个人号码未加密")
		}
		if got, err := OpenNumberText(ctx, domain, stored); err != nil || got != text {
			t.Fatal("加密导致授权报告原文发生变化")
		}
	}
	if stored, err := SealNumberText(ctx, domain, "资产编号 42"); err != nil || stored != "资产编号 42" {
		t.Fatal("没有号码的普通提取文本被修改")
	}
	if _, err := OpenNumberText(ctx, domain, "联系 139 0000 0001"); err == nil {
		t.Fatal("激活后仍接受未正确迁移的报告个人号码")
	}
}

// TestProtectedPersonalField 验证中文长字段随机加密、作用域绑定和密文完整性。
// 参数 t 为只使用临时密钥和合成个人信息的测试环境。
// 返回值 无，任何明文可见或错误密文可解都会导致测试失败。
func TestProtectedPersonalField(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	protector, err := NewProtector(key, bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	const field = "operator_registrations.contact_name/fixture-a"
	plaintext := bytes.Repeat([]byte("合成个人资料"), 50)
	first, err := protector.Encrypt(field, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	second, err := protector.Encrypt(field, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) || bytes.Contains(first, plaintext) {
		t.Fatal("个人字段应使用随机加密并以密文保存")
	}
	decoded, err := protector.Decrypt(field, first)
	if err != nil || !bytes.Equal(decoded, plaintext) {
		t.Fatal("未能恢复加密前的字段")
	}
	if _, err := protector.Decrypt(field+"-other", first); err == nil {
		t.Fatal("原字段的密文能够用另一个作用域解密")
	}
	first[len(first)-1] ^= 1
	if _, err := protector.Decrypt(field, first); err == nil {
		t.Fatal("篡改的密文被接受")
	}
	if _, err := protector.Decrypt(field, []byte("历史明文")); err == nil {
		t.Fatal("正式运行路径将明文识别为加密数据")
	}
}

// TestLoadProtectorFiles 验证密钥仅从受限文件加载，能读取常用的 PKCS#8 格式。
// 参数 t 为本地生成和保存合成密钥的测试环境。
// 返回值 无，密钥文件权限过宽或密钥解析错误时断言失败。
func TestLoadProtectorFiles(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	privateFile := filepath.Join(dir, "synthetic-private.pem")
	lookupFile := filepath.Join(dir, "synthetic-lookup.hex")
	if err := os.WriteFile(privateFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lookupFile, []byte(hex.EncodeToString(bytes.Repeat([]byte{4}, 32))+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProtectorFiles(privateFile, lookupFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(privateFile, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProtectorFiles(privateFile, lookupFile); err == nil {
		t.Fatal("接受了任何用户均可读取的私钥文件")
	}
}

// TestPersonalLookupIndex 验证精确查询使用域隔离的带密钥摘要，并支持独立更换加密密钥。
// 参数 t 为使用临时 RSA 密钥和独立查询密钥的测试环境。
// 返回值 无，不同字段可关联、缺少密钥或轮换破坏精确查询时失败。
func TestPersonalLookupIndex(t *testing.T) {
	first, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	indexKey := bytes.Repeat([]byte{2}, 32)
	p, err := NewProtector(first, indexKey)
	if err != nil {
		t.Fatal(err)
	}
	q, err := NewProtector(second, indexKey)
	if err != nil {
		t.Fatal(err)
	}
	const value = "fixture-sensitive-identifier"
	digest := p.Lookup("account-identifier", []byte(value))
	if !bytes.Equal(digest, q.Lookup("account-identifier", []byte(value))) {
		t.Fatal("更换 RSA 密钥不应改变独立的数据库精确查询索引")
	}
	if bytes.Equal(digest, p.Lookup("another-identifier", []byte(value))) {
		t.Fatal("不同字段使用了同一索引域")
	}
	if _, err := NewProtector(first, []byte("short")); err == nil {
		t.Fatal("接受了无效的独立索引密钥")
	}
	encoded, err := p.Encrypt("field", []byte(value))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Decrypt("field", encoded); err == nil {
		t.Fatal("未知 RSA 密钥的密文被接受")
	}
}
