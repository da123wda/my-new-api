package model

import (
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupErrorStatsTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(":memory:")
	case "mysql":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		driver = mysql.Open(dsn)
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.Open(dsn)
	}

	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)

	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
	})

	require.NoError(t, db.AutoMigrate(&User{}, &APIUserModelMinute{}, &APIErrorStatusMinute{}))
	return db
}

func seedErrorStatsData(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	bucketTs := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	require.NoError(t, db.Create(&User{
		Username: "alice", Password: "x", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, AffCode: "alice-aff",
	}).Error)
	require.NoError(t, db.Create(&User{
		Username: "bob", Password: "x", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, AffCode: "bob-aff",
	}).Error)

	require.NoError(t, db.Create(&APIUserModelMinute{
		BucketTs: bucketTs, UserId: 1, ModelName: "gpt", TotalCount: 10, ErrorCount: 1,
	}).Error)
	require.NoError(t, db.Create(&APIUserModelMinute{
		BucketTs: bucketTs, UserId: 1, ModelName: "claude", TotalCount: 5, ErrorCount: 2,
	}).Error)
	require.NoError(t, db.Create(&APIUserModelMinute{
		BucketTs: bucketTs, UserId: 2, ModelName: "gpt", TotalCount: 20, ErrorCount: 0,
	}).Error)

	require.NoError(t, db.Create(&APIErrorStatusMinute{
		RequestId: "req-1", BucketTs: bucketTs, UserId: 1, ModelName: "gpt", HttpStatus: 502,
	}).Error)
	require.NoError(t, db.Create(&APIErrorStatusMinute{
		RequestId: "req-2", BucketTs: bucketTs, UserId: 1, ModelName: "claude", HttpStatus: 400,
	}).Error)
	require.NoError(t, db.Create(&APIErrorStatusMinute{
		RequestId: "req-3", BucketTs: bucketTs, UserId: 1, ModelName: "claude", HttpStatus: 429,
	}).Error)

	return bucketTs
}

func TestQueryErrorStats(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := setupErrorStatsTestDB(t, dialect)
			bucketTs := seedErrorStatsData(t, db)

			query := func(dimension ErrorStatsDimension, statusCodes []int, userId int, modelName string) *ErrorStatsResult {
				t.Helper()
				result, err := QueryErrorStats(ErrorStatsQuery{
					StartTsMs:   bucketTs - 1,
					EndTsMs:     bucketTs + 60_000,
					StatusCodes: statusCodes,
					UserId:      userId,
					ModelName:   modelName,
					Dimension:   dimension,
				})
				require.NoError(t, err)
				return result
			}

			t.Run("summary totals", func(t *testing.T) {
				result := query(ErrorStatsDimensionStatus, nil, 0, "")
				assert.Equal(t, int64(35), result.TotalRequests)
				assert.Equal(t, int64(3), result.TotalErrors)
				assert.InDelta(t, 3.0/35.0, result.ErrorRate, 1e-9)
			})

			t.Run("dimension status", func(t *testing.T) {
				result := query(ErrorStatsDimensionStatus, nil, 0, "")
				rows := result.Rows.([]ErrorStatsByStatus)
				byStatus := make(map[int]int64, len(rows))
				for _, row := range rows {
					byStatus[row.HttpStatus] = row.Count
				}
				require.Len(t, byStatus, 3)
				assert.Equal(t, int64(1), byStatus[502])
				assert.Equal(t, int64(1), byStatus[400])
				assert.Equal(t, int64(1), byStatus[429])
			})

			t.Run("dimension status filtered by codes", func(t *testing.T) {
				result := query(ErrorStatsDimensionStatus, []int{400, 429}, 0, "")
				rows := result.Rows.([]ErrorStatsByStatus)
				byStatus := make(map[int]int64, len(rows))
				for _, row := range rows {
					byStatus[row.HttpStatus] = row.Count
				}
				require.Len(t, byStatus, 2)
				assert.Equal(t, int64(1), byStatus[400])
				assert.Equal(t, int64(1), byStatus[429])
			})

			t.Run("dimension model", func(t *testing.T) {
				result := query(ErrorStatsDimensionModel, nil, 0, "")
				rows := result.Rows.([]ErrorStatsByModel)
				byModel := make(map[string]ErrorStatsByModel, len(rows))
				for _, row := range rows {
					byModel[row.ModelName] = row
				}
				require.Len(t, byModel, 2)
				assert.Equal(t, int64(30), byModel["gpt"].Total)
				assert.Equal(t, int64(1), byModel["gpt"].Errors)
				assert.Equal(t, int64(5), byModel["claude"].Total)
				assert.Equal(t, int64(2), byModel["claude"].Errors)
			})

			t.Run("dimension user", func(t *testing.T) {
				result := query(ErrorStatsDimensionUser, nil, 0, "")
				rows := result.Rows.([]ErrorStatsByUser)
				byUser := make(map[int]ErrorStatsByUser, len(rows))
				for _, row := range rows {
					byUser[row.UserId] = row
				}
				require.Len(t, byUser, 2)
				assert.Equal(t, "alice", byUser[1].Username)
				assert.Equal(t, int64(15), byUser[1].Total)
				assert.Equal(t, int64(3), byUser[1].Errors)
				assert.InDelta(t, 0.2, byUser[1].ErrorRate, 1e-9)
				assert.Equal(t, "bob", byUser[2].Username)
				assert.Equal(t, int64(20), byUser[2].Total)
				assert.Equal(t, int64(0), byUser[2].Errors)
				assert.InDelta(t, 0.0, byUser[2].ErrorRate, 1e-9)
			})

			t.Run("filter by user id", func(t *testing.T) {
				result := query(ErrorStatsDimensionModel, nil, 1, "")
				assert.Equal(t, int64(15), result.TotalRequests)
				assert.Equal(t, int64(3), result.TotalErrors)
				rows := result.Rows.([]ErrorStatsByModel)
				require.Len(t, rows, 2)
			})

			t.Run("filter by model name", func(t *testing.T) {
				result := query(ErrorStatsDimensionModel, nil, 0, "gpt")
				assert.Equal(t, int64(30), result.TotalRequests)
				assert.Equal(t, int64(1), result.TotalErrors)
				rows := result.Rows.([]ErrorStatsByModel)
				require.Len(t, rows, 1)
				assert.Equal(t, "gpt", rows[0].ModelName)
			})
		})
	}
}
