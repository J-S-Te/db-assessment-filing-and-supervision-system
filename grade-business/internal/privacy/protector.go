package privacy

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
)

const (
	rsaKeyBits     = 2048
	dataKeySize    = 32
	envelopeFormat = 1
	headerSize     = 1 + 16
	wrapLabel      = "grade-business/pii/rsa-oaep/v1"
	// MaxPlaintextBytes 是一份认证密文支持的最大明文长度。
	MaxPlaintextBytes = 16 << 20
)

var errEnvelope = errors.New("个人信息密文无法验证")

// Protector 持有相互独立的个人信息加密密钥与精确匹配索引密钥。
type Protector struct {
	private  *rsa.PrivateKey
	header   [headerSize]byte
	indexKey [dataKeySize]byte
}

// NewProtector 校验保护个人信息所需的两把密钥。
// 参数 private 为受限运行环境提供的 RSA 私钥，indexKey 为独立生成的索引密钥。
// 返回值 可并发使用的保护器，密钥长度或内容有误时返回错误。
func NewProtector(private *rsa.PrivateKey, indexKey []byte) (*Protector, error) {
	if private == nil || private.N == nil || private.N.BitLen() != rsaKeyBits || private.Validate() != nil {
		return nil, errors.New("个人信息加密需要有效的 RSA-2048 私钥")
	}
	if len(indexKey) != dataKeySize {
		return nil, errors.New("个人信息索引需要独立的 32 字节密钥")
	}
	private.Precompute()
	result := &Protector{private: private}
	keyID := sha256.Sum256(x509.MarshalPKCS1PublicKey(&private.PublicKey))
	result.header[0] = envelopeFormat
	copy(result.header[1:], keyID[:])
	copy(result.indexKey[:], indexKey)
	return result, nil
}

// Encrypt 生成每次独立的密文，使用 RSA-OAEP-SHA-256 包裹 AES-256-GCM 数据密钥。
// 参数 scope 为绑定的业务字段和记录标识，plaintext 为待保护的原始字节。
// 返回值 版本标识、被包裹的密钥及认证密文，失败时返回错误。
func (p *Protector) Encrypt(scope string, plaintext []byte) ([]byte, error) {
	if scope == "" || len(plaintext) > MaxPlaintextBytes {
		return nil, errors.New("个人信息加密上下文为空或内容超限")
	}
	var dataKey [dataKeySize]byte
	if _, err := rand.Read(dataKey[:]); err != nil {
		return nil, err
	}
	defer clear(dataKey[:])
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, &p.private.PublicKey, dataKey[:], []byte(wrapLabel))
	if err != nil {
		return nil, err
	}
	aead, err := dataCipher(dataKey[:])
	if err != nil {
		return nil, err
	}
	envelope := make([]byte, 0, headerSize+len(wrapped)+len(plaintext)+aead.Overhead())
	envelope = append(envelope, p.header[:]...)
	envelope = append(envelope, wrapped...)
	return aead.Seal(envelope, nil, plaintext, []byte(scope)), nil
}

// Decrypt 验证密文格式及作用域，再恢复合法调用方读取的原始值。
// 参数 scope 必须与加密时一致，envelope 为数据库取出的完整密文。
// 返回值 原始字节，密钥、上下文错误或密文被篡改时返回统一验证错误。
func (p *Protector) Decrypt(scope string, envelope []byte) ([]byte, error) {
	const gcmOverhead = 12 + 16
	start := headerSize + p.private.Size()
	if scope == "" || len(envelope) < start+gcmOverhead || len(envelope) > start+gcmOverhead+MaxPlaintextBytes ||
		!bytes.Equal(envelope[:headerSize], p.header[:]) {
		return nil, errEnvelope
	}
	dataKey, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, p.private, envelope[headerSize:start], []byte(wrapLabel))
	if err != nil || len(dataKey) != dataKeySize {
		clear(dataKey)
		return nil, errEnvelope
	}
	defer clear(dataKey)
	aead, err := dataCipher(dataKey)
	if err != nil {
		return nil, errEnvelope
	}
	plaintext, err := aead.Open(nil, nil, envelope[start:], []byte(scope))
	if err != nil {
		return nil, errEnvelope
	}
	return plaintext, nil
}

// Lookup 生成指定字段的不可逆精确查询索引。
// 参数 domain 是固定字段域，normalized 是调用方按业务规则规范化的查询值。
// 返回值 可用于等值查询及唯一约束的 HMAC-SHA-256 摘要。
func (p *Protector) Lookup(domain string, normalized []byte) []byte {
	mac := hmac.New(sha256.New, p.indexKey[:])
	mac.Write([]byte("grade-business/pii/index/v1\x00" + domain + "\x00"))
	mac.Write(normalized)
	return mac.Sum(nil)
}

// dataCipher 建立为密文自动生成随机 nonce 的认证加密算法。
// 参数 key 为每个密文独立生成的数据密钥。
// 返回值 AES-GCM 算法对象或密钥初始化错误。
func dataCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
