// Package trace 记录一次客户端请求的完整执行过程。
//
// 实现只做三件事：在 gin.Context 上挂一个请求级 Session、在既有流程的
// 采集点旁挂记录、请求结束后异步批量落库。不改写转发与重试逻辑。
//
// 设计说明见桌面文档《NewAPI-请求链路追踪方案.md》。
package trace

import (
	"os"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

// traceDisabledByEnv 只读取一次环境变量；主库类型每次判断，便于测试切换。
var traceDisabledByEnv = sync.OnceValue(func() bool {
	return os.Getenv("TRACE_ENABLED") == "false"
})

// Enabled 报告追踪是否可用。
//
// 追踪表使用 PostgreSQL 原生类型与 ON CONFLICT 语义，非 PG 主库直接关闭，
// 避免写入必然失败的表。TRACE_ENABLED=false 可强制关闭。
func Enabled() bool {
	return common.UsingMainDatabase(common.DatabaseTypePostgreSQL) && !traceDisabledByEnv()
}
