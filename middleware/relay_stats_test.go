package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// setupRelayStatsTestDB 为 relay stats 写路径准备隔离数据库。sqlite 始终运行，
// mysql/postgres 仅在配置了 TEST_RELAY_STATS_{MYSQL,POSTGRES}_DSN 时运行。
func setupRelayStatsTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	dsn := ""
	if dialect != "sqlite" {
		dsn = os.Getenv("TEST_RELAY_STATS_" + strings.ToUpper(dialect) + "_DSN")
		if dsn == "" {
			t.Skip("relay stats test DSN not configured")
		}
	}

	previousDB := model.DB
	previousMain := common.MainDatabaseType()
	previousLog := common.LogDatabaseType()
	previousPath := common.SQLitePath
	previousMaster := common.IsMasterNode
	previousRedis := common.RedisEnabled

	common.SQLitePath = t.TempDir() + "/relay_stats.db"
	common.IsMasterNode = false
	common.RedisEnabled = false
	t.Setenv("SQL_DSN", dsn)
	require.NoError(t, model.InitDB())
	database := model.DB
	database.Config.NamingStrategy = schema.NamingStrategy{TablePrefix: "relay_stats_" + strings.ReplaceAll(common.GetUUID(), "-", "") + "_"}
	require.NoError(t, database.AutoMigrate(&model.APIUserModelMinute{}, &model.APIErrorStatusMinute{}))

	t.Cleanup(func() {
		require.NoError(t, database.Migrator().DropTable(&model.APIErrorStatusMinute{}, &model.APIUserModelMinute{}))
		model.DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.SQLitePath = previousPath
		common.IsMasterNode = previousMaster
		common.RedisEnabled = previousRedis
		sqlDB, err := database.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})

	query := "SELECT version()"
	if dialect == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, database.Raw(query).Scan(&version).Error)
	t.Logf("database version: %s", version)
	return database
}

// TestWriteRelayStatsBatch 验证最终结果统计的核心口径：汇总表按 (分钟, 用户, 模型)
// 累加 TotalCount/ErrorCount，报错明细按状态码落一行，且相同主键重复写入时明细表幂等、
// 汇总表继续累加。
func TestWriteRelayStatsBatch(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := setupRelayStatsTestDB(t, dialect)
			now := time.Now()
			bucketTs := time.Date(now.Year(), now.Month(), now.Day(),
				now.Hour(), now.Minute(), 0, 0, now.Location()).UnixMilli()

			write := func(records ...model.RelayStatsRecord) {
				require.NoError(t, model.WriteRelayStatsBatch(records))
			}

			write(
				model.RelayStatsRecord{RequestId: "req-1", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 200, IsError: false},
				model.RelayStatsRecord{RequestId: "req-2", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 502, IsError: true},
				model.RelayStatsRecord{RequestId: "req-3", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 429, IsError: true},
				model.RelayStatsRecord{RequestId: "req-4", BucketTs: bucketTs, UserId: 2, ModelName: "claude", HttpStatus: 400, IsError: true},
			)

			assertSummary := func(userId int, modelName string, total, errs int64) {
				t.Helper()
				var summary model.APIUserModelMinute
				require.NoError(t, db.Where("user_id = ? AND model_name = ?", userId, modelName).First(&summary).Error)
				assert.Equal(t, total, summary.TotalCount, "total count for user %d model %s", userId, modelName)
				assert.Equal(t, errs, summary.ErrorCount, "error count for user %d model %s", userId, modelName)
			}

			assertSummary(1, "gpt", 3, 2)
			assertSummary(2, "claude", 1, 1)

			var statusCodes []int
			require.NoError(t, db.Model(&model.APIErrorStatusMinute{}).Order("request_id").Pluck("http_status", &statusCodes).Error)
			assert.ElementsMatch(t, []int{400, 429, 502}, statusCodes)

			// 同 (分钟, 用户, 模型) 再次写入时汇总累加。
			write(
				model.RelayStatsRecord{RequestId: "req-5", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 200, IsError: false},
				model.RelayStatsRecord{RequestId: "req-6", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 500, IsError: true},
			)
			assertSummary(1, "gpt", 5, 3)

			// 相同 RequestId 的报错明细重复写入被忽略，汇总表仍按请求累加。
			write(model.RelayStatsRecord{RequestId: "req-2", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 502, IsError: true})
			assertSummary(1, "gpt", 6, 4)

			var errCount int64
			require.NoError(t, db.Model(&model.APIErrorStatusMinute{}).Count(&errCount).Error)
			assert.Equal(t, int64(4), errCount)
		})
	}
}

// TestRelayStatsFinalStatus 验证 SSE 流式报错盲区：响应头已以 200 发出后，
// controller 回填到 StreamStatus 的失败状态码应覆盖 c.Writer.Status()。
func TestRelayStatsFinalStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newContext := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		return c
	}

	t.Run("plain http status", func(t *testing.T) {
		c := newContext()
		c.Status(http.StatusBadRequest)
		assert.Equal(t, http.StatusBadRequest, relayStatsFinalStatus(c))
	})

	t.Run("stream failed overrides 200", func(t *testing.T) {
		c := newContext()
		c.Status(http.StatusOK)
		status := relaycommon.NewStreamStatus()
		status.MarkFailed("upstream_error", "api_error", http.StatusBadGateway)
		common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
		assert.Equal(t, http.StatusBadGateway, relayStatsFinalStatus(c))
	})

	t.Run("stream completed keeps 200", func(t *testing.T) {
		c := newContext()
		c.Status(http.StatusOK)
		status := relaycommon.NewStreamStatus()
		status.MarkCompleted()
		common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
		assert.Equal(t, http.StatusOK, relayStatsFinalStatus(c))
	})

	t.Run("no stream status keeps writer status", func(t *testing.T) {
		c := newContext()
		c.Status(http.StatusOK)
		assert.Equal(t, http.StatusOK, relayStatsFinalStatus(c))
	})
}
