package privacy

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"os"
)

// LoadProtectorFiles 从业务数据库外部加载 RSA 私钥和独立的索引密钥。
// 参数 privateFile 为 PKCS#8 或 PKCS#1 PEM 文件，indexFile 为 32 字节密钥的十六进制文件。
// 返回值 用于数据库字段保护的密钥对象，失败时返回不含密钥内容的错误。
func LoadProtectorFiles(privateFile, indexFile string) (*Protector, error) {
	encoded, err := readRestrictedFile(privateFile, 8192)
	if err != nil {
		return nil, errors.New("无法安全读取个人信息 RSA 私钥文件")
	}
	defer clear(encoded)
	private, err := parsePrivateKey(encoded)
	if err != nil {
		return nil, err
	}
	index, err := readRestrictedFile(indexFile, 128)
	if err != nil {
		return nil, errors.New("无法安全读取个人信息索引密钥文件")
	}
	defer clear(index)
	var decoded [dataKeySize]byte
	defer clear(decoded[:])
	value := bytes.TrimSpace(index)
	if len(value) != hex.EncodedLen(dataKeySize) {
		return nil, errors.New("个人信息索引密钥文件需要 64 位十六进制字符")
	}
	if _, err := hex.Decode(decoded[:], value); err != nil {
		return nil, errors.New("个人信息索引密钥包含无效字符")
	}
	return NewProtector(private, decoded[:])
}

// readRestrictedFile 只读取当前运行账号拥有读权限且其他账号不能读的密钥文件。
// 参数 filename 为运行配置中的文件地址，limit 为允许读取的字节上限。
// 返回值 密钥文件内容或访问、权限、类型及大小错误。
func readRestrictedFile(filename string, limit int64) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() < 1 || info.Size() > limit {
		return nil, errors.New("密钥文件必须是仅所有者可访问且大小受限的常规文件")
	}
	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(content)) > limit {
		clear(content)
		return nil, errors.New("密钥文件读取失败或内容超限")
	}
	return content, nil
}

// parsePrivateKey 将完整的 PEM 文件解析为 RSA 私钥，不允许夹带额外密钥块。
// 参数 content 为已读取的 PEM 字节。
// 返回值 RSA 私钥，文件类型或内容不匹配时返回统一错误。
func parsePrivateKey(content []byte) (*rsa.PrivateKey, error) {
	invalid := errors.New("个人信息 RSA 私钥必须使用单个 PKCS#8 或 PKCS#1 PEM 块")
	block, rest := pem.Decode(bytes.TrimSpace(content))
	if block == nil || len(bytes.TrimSpace(rest)) != 0 || len(block.Headers) != 0 {
		return nil, invalid
	}
	defer clear(block.Bytes)
	switch block.Type {
	case "PRIVATE KEY":
		value, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		key, isRSA := value.(*rsa.PrivateKey)
		if err == nil && isRSA {
			return key, nil
		}
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err == nil {
			return key, nil
		}
	}
	return nil, invalid
}
