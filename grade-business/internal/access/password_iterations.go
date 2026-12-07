//go:build !fasttest

package access

// passwordIterations 固定生产口令派生迭代轮数，满足 OWASP PBKDF2-HMAC-SHA256 要求。
const passwordIterations = 600_000
