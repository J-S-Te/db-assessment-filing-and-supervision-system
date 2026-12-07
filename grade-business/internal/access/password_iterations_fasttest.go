//go:build fasttest

package access

// passwordIterations 仅供非密码类业务集成测试通过 -tags fasttest 加速执行，不进入生产构建。
const passwordIterations = 1_000
