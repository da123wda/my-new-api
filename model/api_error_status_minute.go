package model

// APIErrorStatusMinute 记录最终失败（状态码不为 200）的客户端请求。
//
// 每个请求恒定只有一行，由 RequestId 唯一标识。
// 只记录最终结果，上游重试过程中的中间状态码不落表。
type APIErrorStatusMinute struct {
	// RequestId 是客户端请求 ID
	RequestId string `json:"request_id" gorm:"primaryKey;size:64"`

	// BucketTs 是分钟对齐的 Unix 毫秒时间戳，BucketTs%60000 == 0。
	BucketTs int64 `json:"bucket_ts"`

	// UserId 是请求所属用户；0 表示请求在解析出用户之前就被拒绝。
	UserId int `json:"user_id"`

	// ModelName 是请求里的原始模型名；渠道选择前就失败的请求为空字符串。
	ModelName string `json:"model_name" gorm:"size:128;default:''"`

	// HttpStatus 最终返回给客户端的状态码
	HttpStatus int `json:"http_status"`

	CreatedAt int64 `json:"created_at" gorm:"autoCreateTime:milli"`

	UpdatedAt int64 `json:"updated_at" gorm:"autoUpdateTime:milli"`
}

func (APIErrorStatusMinute) TableName() string {
	return "api_error_status_minute"
}

// ErrorStatsDetail 是单条最终报错明细。
type ErrorStatsDetail struct {
	RequestId  string `json:"request_id"`
	BucketTs   int64  `json:"bucket_ts"`
	UserId     int    `json:"user_id"`
	Username   string `json:"username"`
	ModelName  string `json:"model_name"`
	HttpStatus int    `json:"http_status"`
	CreatedAt  int64  `json:"created_at"`
}

// QueryErrorStatsDetail 分页查询最终报错明细。
func QueryErrorStatsDetail(startTsMs, endTsMs int64, statusCodes []int, userId int, modelName string, page, pageSize int) ([]ErrorStatsDetail, int64, error) {
	q := ErrorStatsQuery{
		StartTsMs:   startTsMs,
		EndTsMs:     endTsMs,
		StatusCodes: statusCodes,
		UserId:      userId,
		ModelName:   modelName,
	}
	where, args := errorStatsDetailWhere(q)

	var total int64
	countSQL := "SELECT COUNT(*) FROM api_error_status_minute" + buildErrorStatsWhere(where)
	if err := DB.Raw(countSQL, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	selectArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	selectSQL := "SELECT request_id, bucket_ts, user_id, model_name, http_status, created_at FROM api_error_status_minute" + buildErrorStatsWhere(where) + " ORDER BY bucket_ts DESC LIMIT ? OFFSET ?"
	var rows []ErrorStatsDetail
	if err := DB.Raw(selectSQL, selectArgs...).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}

	if len(rows) > 0 {
		userIds := make([]int, 0, len(rows))
		for _, row := range rows {
			userIds = append(userIds, row.UserId)
		}
		var users []User
		if err := DB.Model(&User{}).Select("id, username").Where("id IN ?", userIds).Find(&users).Error; err != nil {
			return nil, 0, err
		}
		usernameMap := make(map[int]string, len(users))
		for _, user := range users {
			usernameMap[user.Id] = user.Username
		}
		for i := range rows {
			rows[i].Username = usernameMap[rows[i].UserId]
		}
	}

	return rows, total, nil
}
