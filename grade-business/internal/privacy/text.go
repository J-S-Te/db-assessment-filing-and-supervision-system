package privacy

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

const (
	textPrefix  = "pii:v1:"
	aliasPrefix = "PII."
)

const personalIdentifierPattern = `^(1[3-9][0-9]{9}|[0-9]{15}|[0-9]{17}[0-9xX])$`

var personalIdentifier = regexp.MustCompile(personalIdentifierPattern)

type protectorContextKey struct{}

// WithProtector 将隔离测试或业务运行环境配置的保护器传给后续读写。
// 参数 ctx 为原始操作上下文，protector 为已验证的加密密钥。
// 返回值 继承取消、期限和授权信息的上下文。
func WithProtector(ctx context.Context, protector *Protector) context.Context {
	return context.WithValue(ctx, protectorContextKey{}, protector)
}

// HasProtector 判断请求是否使用已经启用的个人信息加密模式。
// 参数 ctx 为当前操作上下文。
// 返回值 配置了保护器时为真。
func HasProtector(ctx context.Context) bool {
	return contextProtector(ctx) != nil
}

// contextProtector 取出当前操作继承的加密密钥。
// 参数 ctx 为当前操作上下文。
// 返回值 已配置的保护器，迁移前的兼容模式为空。
func contextProtector(ctx context.Context) *Protector {
	value, _ := ctx.Value(protectorContextKey{}).(*Protector)
	return value
}

// SealText 把非空联系方式转换为可存入现有文本列的密文。
// 参数 ctx 为业务上下文，domain 为固定字段域，value 为原始值。
// 返回值 可持久化的密文或迁移前的兼容值，失败时返回错误。
func SealText(ctx context.Context, domain, value string) (string, error) {
	p := contextProtector(ctx)
	if p == nil || value == "" {
		return value, nil
	}
	sealed, err := p.Encrypt(domain, []byte(value))
	if err != nil {
		return "", err
	}
	return textPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// OpenText 为已授权的调用方解密已存储的联系方式。
// 参数 ctx 为业务上下文，domain 为加密时的固定字段域，value 为数据库值。
// 返回值 原始值，启用后出现明文、密钥缺失或密文损坏时返回错误。
func OpenText(ctx context.Context, domain, value string) (string, error) {
	p := contextProtector(ctx)
	if value == "" || (p == nil && !strings.HasPrefix(value, textPrefix)) {
		return value, nil
	}
	if p == nil || !strings.HasPrefix(value, textPrefix) {
		return "", errEnvelope
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(value, textPrefix))
	if err != nil {
		return "", errEnvelope
	}
	plain, err := p.Decrypt(domain, sealed)
	return string(plain), err
}

// SearchIdentifier 生成数据库用于精确匹配和唯一约束的账号或人员编号。
// 参数 ctx 为业务上下文，domain 为固定索引域，value 为现有规范化处理后的用户输入。
// 返回值 手机号或身份证号的带密钥别名，普通业务编号保持原值。
func SearchIdentifier(ctx context.Context, domain, value string) string {
	p := contextProtector(ctx)
	if p == nil || !personalIdentifier.MatchString(value) {
		return value
	}
	digest := p.Lookup(domain, []byte(strings.ToLower(value)))
	return aliasPrefix + hex.EncodeToString(digest[:30])
}

// SealIdentifier 为作为账号或人员编号的手机号和身份证号准备别名与可解密密文。
// 参数 ctx 为业务上下文，domain 为固定字段域，value 为原始标识。
// 返回值 存储别名及个人信息密文，普通业务编号只保存原值。
func SealIdentifier(ctx context.Context, domain, value string) (string, string, error) {
	alias := SearchIdentifier(ctx, domain, value)
	if alias == value {
		if HasProtector(ctx) && strings.HasPrefix(value, aliasPrefix) {
			return "", "", errors.New("业务标识使用了保留的个人信息索引格式")
		}
		return value, "", nil
	}
	sealed, err := SealText(ctx, domain, value)
	return alias, sealed, err
}

// OpenIdentifier 读取并验证数据库中的原始账号或人员编号。
// 参数 ctx 为业务上下文，domain 为固定字段域，alias 和 sealed 为数据库中的两列。
// 返回值 用户原始标识或密钥、加密状态及索引校验错误。
func OpenIdentifier(ctx context.Context, domain, alias, sealed string) (string, error) {
	if sealed == "" {
		if strings.HasPrefix(alias, aliasPrefix) || (HasProtector(ctx) && personalIdentifier.MatchString(alias)) {
			return "", errEnvelope
		}
		return alias, nil
	}
	plain, err := OpenText(ctx, domain, sealed)
	if err != nil || !strings.HasPrefix(alias, aliasPrefix) || SearchIdentifier(ctx, domain, plain) != alias {
		return "", errEnvelope
	}
	return plain, nil
}
