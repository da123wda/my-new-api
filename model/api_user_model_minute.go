package model

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// APIUserModelMinute 是客户端请求最终结果的一分钟汇总表。
//
// 每个客户端请求无论经历多少次上游重试，都只按最终返回给客户端的结果记录一次。
// 每个 (分钟, 用户, 模型) 恒定只有一行，写入时累加。
// TotalCount = SuccessCount + ErrorCount。
type APIUserModelMinute struct {
	// BucketTs 是分钟对齐的 Unix 毫秒时间戳，BucketTs%60000 == 0。
	BucketTs int64 `json:"bucket_ts" gorm:"primaryKey;autoIncrement:false"`

	// UserId 是请求所属用户；0 表示请求在解析出用户之前就被拒绝。
	UserId int `json:"user_id" gorm:"primaryKey;autoIncrement:false"`

	// ModelName 是请求里的原始模型名；渠道选择前就失败的请求为空字符串。
	ModelName string `json:"model_name" gorm:"primaryKey;autoIncrement:false;size:128;default:''"`

	// TotalCount 是该分钟的请求总数。
	TotalCount int64 `json:"total_count" gorm:"default:0"`

	// ErrorCount 是请求失败。
	ErrorCount int64 `json:"error_count" gorm:"default:0"`

	// CreatedAt 是该行首次落库的 Unix 毫秒时间戳。
	CreatedAt int64 `json:"created_at" gorm:"autoCreateTime:milli"`

	// UpdatedAt 是该行最后一次更新的 Unix 毫秒时间戳
	UpdatedAt int64 `json:"updated_at" gorm:"autoUpdateTime:milli"`
}

func (APIUserModelMinute) TableName() string {
	return "api_user_model_minute"
}

// RelayStatsRecord 是单个客户端请求的最终结果快照。每个请求只产生一条记录，
// 因此上游重试过程中的中间状态码不会进入统计。
type RelayStatsRecord struct {
	RequestId  string
	BucketTs   int64
	UserId     int
	ModelName  string
	HttpStatus int
	IsError    bool
}

// WriteRelayStatsBatch 在单个事务里写入一批最终结果：
// 汇总表按 (分钟, 用户, 模型) 累加 TotalCount/ErrorCount，报错明细按状态码落一行。
func WriteRelayStatsBatch(records []RelayStatsRecord) error {
	summaries := make(map[string]*APIUserModelMinute)
	errorRows := make([]APIErrorStatusMinute, 0, len(records))

	for _, record := range records {
		key := fmt.Sprintf("%d:%d:%s", record.BucketTs, record.UserId, record.ModelName)
		summary, ok := summaries[key]
		if !ok {
			summary = &APIUserModelMinute{
				BucketTs:  record.BucketTs,
				UserId:    record.UserId,
				ModelName: record.ModelName,
			}
			summaries[key] = summary
		}
		summary.TotalCount++
		if record.IsError {
			summary.ErrorCount++
			errorRows = append(errorRows, APIErrorStatusMinute{
				RequestId:  record.RequestId,
				BucketTs:   record.BucketTs,
				UserId:     record.UserId,
				ModelName:  record.ModelName,
				HttpStatus: record.HttpStatus,
			})
		}
	}

	nowMs := time.Now().UnixMilli()
	return DB.Transaction(func(tx *gorm.DB) error {
		for _, summary := range summaries {
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{
					{Name: "bucket_ts"},
					{Name: "user_id"},
					{Name: "model_name"},
				},
				// PostgreSQL 的 ON CONFLICT DO UPDATE 里未限定列名会与 excluded
				// 冲突（SQLSTATE 42702），必须带上表名限定。
				DoUpdates: clause.Assignments(map[string]any{
					"total_count": gorm.Expr("api_user_model_minute.total_count + ?", summary.TotalCount),
					"error_count": gorm.Expr("api_user_model_minute.error_count + ?", summary.ErrorCount),
					"updated_at":  nowMs,
				}),
			}).Create(summary).Error; err != nil {
				return err
			}
		}
		if len(errorRows) > 0 {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&errorRows).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ErrorStatsDimension 报错统计的分类维度。
type ErrorStatsDimension string

const (
	ErrorStatsDimensionStatus ErrorStatsDimension = "status"
	ErrorStatsDimensionModel  ErrorStatsDimension = "model"
	ErrorStatsDimensionUser   ErrorStatsDimension = "user"
)

// ErrorStatsQuery 是报错统计的查询条件。
type ErrorStatsQuery struct {
	StartTsMs   int64
	EndTsMs     int64
	StatusCodes []int
	UserId      int
	ModelName   string
	Dimension   ErrorStatsDimension
}

// ErrorStatsResult 是报错统计查询结果，Rows 的类型随 Dimension 变化。
type ErrorStatsResult struct {
	TotalRequests int64   `json:"total_requests"`
	TotalErrors   int64   `json:"total_errors"`
	ErrorRate     float64 `json:"error_rate"`
	Rows          any     `json:"rows"`
}

// ErrorStatsByUser 按用户聚合的报错统计。
type ErrorStatsByUser struct {
	UserId    int     `json:"user_id"`
	Username  string  `json:"username"`
	Total     int64   `json:"total"`
	Errors    int64   `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
}

// ErrorStatsByModel 按模型聚合的报错统计。
type ErrorStatsByModel struct {
	ModelName string  `json:"model_name"`
	Total     int64   `json:"total"`
	Errors    int64   `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
}

// ErrorStatsByStatus 按最终 HTTP 状态码聚合的报错明细。
type ErrorStatsByStatus struct {
	HttpStatus int   `json:"http_status"`
	Count      int64 `json:"count"`
}

// buildErrorStatsWhere 把条件片段拼成 WHERE 子句。
func buildErrorStatsWhere(where []string) string {
	if len(where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(where, " AND ")
}

// errorStatsSummaryWhere 汇总表条件：时间 + 用户 + 模型（状态码不参与）。
func errorStatsSummaryWhere(q ErrorStatsQuery) ([]string, []any) {
	where := []string{"bucket_ts >= ?", "bucket_ts <= ?"}
	args := []any{q.StartTsMs, q.EndTsMs}
	if q.UserId > 0 {
		where = append(where, "user_id = ?")
		args = append(args, q.UserId)
	}
	if q.ModelName != "" {
		where = append(where, "model_name LIKE ?")
		args = append(args, "%"+q.ModelName+"%")
	}
	return where, args
}

// errorStatsDetailWhere 明细表条件：时间 + 状态码 + 用户 + 模型。
func errorStatsDetailWhere(q ErrorStatsQuery) ([]string, []any) {
	where := []string{"bucket_ts >= ?", "bucket_ts <= ?"}
	args := []any{q.StartTsMs, q.EndTsMs}
	if len(q.StatusCodes) > 0 {
		placeholders := make([]string, len(q.StatusCodes))
		for i, code := range q.StatusCodes {
			placeholders[i] = "?"
			args = append(args, code)
		}
		where = append(where, "http_status IN ("+strings.Join(placeholders, ", ")+")")
	}
	if q.UserId > 0 {
		where = append(where, "user_id = ?")
		args = append(args, q.UserId)
	}
	if q.ModelName != "" {
		where = append(where, "model_name LIKE ?")
		args = append(args, "%"+q.ModelName+"%")
	}
	return where, args
}

// QueryErrorStats 按条件查询报错统计，Rows 按 Dimension 聚合。
func QueryErrorStats(q ErrorStatsQuery) (*ErrorStatsResult, error) {
	result := &ErrorStatsResult{}

	summaryWhere, summaryArgs := errorStatsSummaryWhere(q)
	var summaryRow struct {
		Total  int64
		Errors int64
	}
	summarySQL := "SELECT COALESCE(SUM(total_count), 0) AS total, COALESCE(SUM(error_count), 0) AS errors FROM api_user_model_minute" + buildErrorStatsWhere(summaryWhere)
	if err := DB.Raw(summarySQL, summaryArgs...).Scan(&summaryRow).Error; err != nil {
		return nil, err
	}
	result.TotalRequests = summaryRow.Total
	result.TotalErrors = summaryRow.Errors
	result.ErrorRate = errorRate(summaryRow.Errors, summaryRow.Total)

	switch q.Dimension {
	case ErrorStatsDimensionStatus:
		rows, err := queryErrorStatsByStatus(q)
		if err != nil {
			return nil, err
		}
		result.Rows = rows
	case ErrorStatsDimensionModel:
		rows, err := queryErrorStatsByModel(q)
		if err != nil {
			return nil, err
		}
		result.Rows = rows
	case ErrorStatsDimensionUser:
		rows, err := queryErrorStatsByUser(q)
		if err != nil {
			return nil, err
		}
		result.Rows = rows
	default:
		return nil, fmt.Errorf("invalid dimension: %s", q.Dimension)
	}

	return result, nil
}

func queryErrorStatsByStatus(q ErrorStatsQuery) ([]ErrorStatsByStatus, error) {
	where, args := errorStatsDetailWhere(q)
	sql := "SELECT http_status, COUNT(*) AS count FROM api_error_status_minute" + buildErrorStatsWhere(where) + " GROUP BY http_status ORDER BY count DESC"
	var rows []ErrorStatsByStatus
	err := DB.Raw(sql, args...).Scan(&rows).Error
	return rows, err
}

func queryErrorStatsByModel(q ErrorStatsQuery) ([]ErrorStatsByModel, error) {
	detailWhere, detailArgs := errorStatsDetailWhere(q)
	errSQL := "SELECT model_name, COUNT(*) AS errors FROM api_error_status_minute" + buildErrorStatsWhere(detailWhere) + " GROUP BY model_name"
	var errRows []struct {
		ModelName string
		Errors    int64
	}
	if err := DB.Raw(errSQL, detailArgs...).Scan(&errRows).Error; err != nil {
		return nil, err
	}

	summaryWhere, summaryArgs := errorStatsSummaryWhere(q)
	totalSQL := "SELECT model_name, COALESCE(SUM(total_count), 0) AS total FROM api_user_model_minute" + buildErrorStatsWhere(summaryWhere) + " GROUP BY model_name"
	var totalRows []struct {
		ModelName string
		Total     int64
	}
	if err := DB.Raw(totalSQL, summaryArgs...).Scan(&totalRows).Error; err != nil {
		return nil, err
	}

	errMap := make(map[string]int64, len(errRows))
	for _, row := range errRows {
		errMap[row.ModelName] = row.Errors
	}
	rows := make([]ErrorStatsByModel, 0, len(totalRows))
	for _, row := range totalRows {
		errors := errMap[row.ModelName]
		rows = append(rows, ErrorStatsByModel{
			ModelName: row.ModelName,
			Total:     row.Total,
			Errors:    errors,
			ErrorRate: errorRate(errors, row.Total),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Errors > rows[j].Errors })
	return rows, nil
}

func queryErrorStatsByUser(q ErrorStatsQuery) ([]ErrorStatsByUser, error) {
	detailWhere, detailArgs := errorStatsDetailWhere(q)
	errSQL := "SELECT user_id, COUNT(*) AS errors FROM api_error_status_minute" + buildErrorStatsWhere(detailWhere) + " GROUP BY user_id"
	var errRows []struct {
		UserId int
		Errors int64
	}
	if err := DB.Raw(errSQL, detailArgs...).Scan(&errRows).Error; err != nil {
		return nil, err
	}

	summaryWhere, summaryArgs := errorStatsSummaryWhere(q)
	totalSQL := "SELECT user_id, COALESCE(SUM(total_count), 0) AS total FROM api_user_model_minute" + buildErrorStatsWhere(summaryWhere) + " GROUP BY user_id"
	var totalRows []struct {
		UserId int
		Total  int64
	}
	if err := DB.Raw(totalSQL, summaryArgs...).Scan(&totalRows).Error; err != nil {
		return nil, err
	}

	errMap := make(map[int]int64, len(errRows))
	for _, row := range errRows {
		errMap[row.UserId] = row.Errors
	}

	usernameMap := map[int]string{}
	userIds := make([]int, 0, len(totalRows))
	for _, row := range totalRows {
		userIds = append(userIds, row.UserId)
	}
	if len(userIds) > 0 {
		var users []User
		if err := DB.Model(&User{}).Select("id, username").Where("id IN ?", userIds).Find(&users).Error; err != nil {
			return nil, err
		}
		for _, user := range users {
			usernameMap[user.Id] = user.Username
		}
	}

	rows := make([]ErrorStatsByUser, 0, len(totalRows))
	for _, row := range totalRows {
		errors := errMap[row.UserId]
		rows = append(rows, ErrorStatsByUser{
			UserId:    row.UserId,
			Username:  usernameMap[row.UserId],
			Total:     row.Total,
			Errors:    errors,
			ErrorRate: errorRate(errors, row.Total),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Errors > rows[j].Errors })
	return rows, nil
}

func errorRate(errors, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(errors) / float64(total)
}
