package trace

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	persistQueueSize = 4096
	persistBatchSize = 200
	persistInterval  = time.Second
)

var persistQueue = startPersister()

// startPersister 启动批量落库协程并返回投递队列。
//
// 追踪是诊断数据，不是审计数据：这里刻意不做本地 spool 强持久化。
// 每请求 fsync 一个文件在千 QPS 下会打满容器 IO，代价与收益不成比例。
func startPersister() chan<- model.TraceRecord {
	queue := make(chan model.TraceRecord, persistQueueSize)
	go func() {
		batch := make([]model.TraceRecord, 0, persistBatchSize)
		ticker := time.NewTicker(persistInterval)
		defer ticker.Stop()

		flush := func() {
			if len(batch) == 0 {
				return
			}
			// 元数据进主库，报文进日志库。两条路径独立失败，
			// 报文写失败不影响「重试几次、打哪个渠道」这类核心信息。
			if err := model.InsertTraceRecords(batch); err != nil {
				common.SysError(common.LogText("failed to persist request traces: %s", err.Error()))
			}
			payloads := make([]model.TracePayload, 0, len(batch)*4)
			for _, record := range batch {
				payloads = append(payloads, record.Payloads...)
			}
			if len(payloads) > 0 {
				if err := model.InsertTracePayloads(payloads); err != nil {
					common.SysError(common.LogText("failed to persist request trace payloads: %s", err.Error()))
				}
			}
			batch = batch[:0]
		}

		for {
			select {
			case record, ok := <-queue:
				if !ok {
					flush()
					return
				}
				batch = append(batch, record)
				if len(batch) >= persistBatchSize {
					flush()
				}
			case <-ticker.C:
				flush()
			}
		}
	}()
	return queue
}

// enqueue 投递一次请求的追踪记录。队列满时直接丢弃，不允许阻塞请求转发。
func enqueue(record model.TraceRecord) {
	select {
	case persistQueue <- record:
	default:
	}
}
