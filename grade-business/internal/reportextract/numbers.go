package reportextract

import (
	"context"

	"grade-business/internal/privacy"
)

const (
	originalDomain   = "report_extractions.fields.original"
	valueDomain      = "report_extractions.fields.value"
	correctionDomain = "report_extraction_reviews.changes.value"
)

// SealFieldText 保护提取字段或合规证据快照中包含个人号码的原文与校对值。
// 参数 ctx 为启用加密的操作上下文，original 与 value 为公开原文与可选校对值。
// 返回值 适合落盘的对应值，或加密错误。
func SealFieldText(ctx context.Context, original string, value *string) (string, *string, error) {
	return transformFieldText(ctx, original, value, privacy.SealNumberText)
}

// OpenFieldText 恢复已通过报告归属和授权检查的原文与校对值。
// 参数 ctx 为当前操作上下文，original 与 value 为已读取的原文与可选校对值。
// 返回值 供报告业务读取的对应文本，或密文验证错误。
func OpenFieldText(ctx context.Context, original string, value *string) (string, *string, error) {
	return transformFieldText(ctx, original, value, privacy.OpenNumberText)
}

// transformFieldText 按独立字段域转换原文与校对值，并保留无校对和空串校对的区别。
// 参数 ctx 为业务上下文，original 和 value 为待转换文本，transform 为加密或解密操作。
// 返回值 转换后的字段值，或处理失败的原因。
func transformFieldText(ctx context.Context, original string, value *string,
	transform func(context.Context, string, string) (string, error),
) (string, *string, error) {
	original, err := transform(ctx, originalDomain, original)
	if err != nil || value == nil {
		return original, nil, err
	}
	corrected, err := transform(ctx, valueDomain, *value)
	if err != nil {
		return "", nil, err
	}
	return original, &corrected, nil
}

// sealFields 在写入报告字段时原位保护其中的个人号码。
// 参数 ctx 为业务操作上下文，fields 为只供落盘使用的提取或校对字段。
// 返回值 字段加密失败时返回错误。
func sealFields(ctx context.Context, fields []field) error {
	for i := range fields {
		item := &fields[i]
		original, value, err := SealFieldText(ctx, item.Original, item.Value)
		if err != nil {
			return err
		}
		item.Original, item.Value = original, value
	}
	return nil
}

// sealCorrections 在审计留痕写入前保护用户本次提交的校对文本。
// 参数 ctx 为业务操作上下文，changes 为已校验的校对内容。
// 返回值 校对内容加密失败时返回错误。
func sealCorrections(ctx context.Context, changes []correction) error {
	for i := range changes {
		value, err := privacy.SealNumberText(ctx, correctionDomain, changes[i].Value)
		if err != nil {
			return err
		}
		changes[i].Value = value
	}
	return nil
}
