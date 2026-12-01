package privacy

import (
	"context"
	"crypto/hmac"
	"encoding/base64"
	"errors"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const storageDomain = "personal_number_storage.key_check"

var errStorageKey = errors.New("个人号码加密密钥与已激活业务库不匹配")

// LoadConfiguredProtector 读取应用与运维命令共用的密钥文件配置。
// 参数 无，两个配置项均未设置代表尚未启用加密。
// 返回值 已加载的保护器，配置不完整或无法读取时返回错误。
func LoadConfiguredProtector() (*Protector, error) {
	private := os.Getenv("GRADE_BUSINESS_PII_RSA_KEY_FILE")
	index := os.Getenv("GRADE_BUSINESS_PII_INDEX_KEY_FILE")
	if private == "" && index == "" {
		return nil, nil
	}
	if private == "" || index == "" {
		return nil, errors.New("需要同时配置个人信息 RSA 私钥和独立索引密钥文件")
	}
	return LoadProtectorFiles(private, index)
}

// VerifyStorage 核对数据库激活状态及运行密钥，拒绝使用错误配置加载已加密的数据。
// 参数 ctx 控制数据库读取，pool 为目标业务库，protector 为运行配置的保护器。
// 返回值 数据库状态与运行密钥一致时返回 nil。
func VerifyStorage(ctx context.Context, pool *pgxpool.Pool, protector *Protector) error {
	check, err := readKeyCheck(ctx, pool)
	if err != nil {
		return errors.New("无法读取个人号码加密状态，请确认已应用数据库迁移")
	}
	if check == "" {
		if protector != nil {
			return errors.New("已配置个人信息密钥，请先在维护窗口激活个人号码加密")
		}
		return nil
	}
	return verifyKeyCheck(ctx, protector, check)
}

type keyCheckReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// readKeyCheck 读取激活业务库时保存的加密密钥校验值。
// 参数 ctx 控制查询，db 为业务库或加密迁移事务。
// 返回值 已保存的密文，尚未激活时为空。
func readKeyCheck(ctx context.Context, db keyCheckReader) (string, error) {
	var value string
	err := db.QueryRow(ctx, "SELECT key_check FROM personal_number_storage WHERE singleton").Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// verifyKeyCheck 验证加密私钥和独立等值索引密钥同时与当前数据库对应。
// 参数 ctx 为业务操作上下文，p 为运行密钥，value 为数据库校验密文。
// 返回值 任一密钥不匹配、缺失或校验密文损坏时返回错误。
func verifyKeyCheck(ctx context.Context, p *Protector, value string) error {
	if p == nil {
		return errStorageKey
	}
	plain, err := OpenText(WithProtector(ctx, p), storageDomain, value)
	if err != nil || !hmac.Equal([]byte(plain), []byte(storageProof(p))) {
		return errStorageKey
	}
	return nil
}

// storageProof 将索引密钥绑定到数据库的 RSA 加密校验值中。
// 参数 p 为当前环境的有效保护器。
// 返回值 固定业务域下的索引校验摘要，交由 RSA 信封加密后保存。
func storageProof(p *Protector) string {
	return base64.RawURLEncoding.EncodeToString(p.Lookup(storageDomain, []byte("number-storage-v1")))
}
