package trace

import (
	"bufio"
	"net"

	"github.com/gin-gonic/gin"
)

// responseWriter 旁挂客户端响应，统计真正写回客户端的字节数。
//
// 必须装在 writer 链的最底层：streamKeepAliveWriter（relay/helper）与
// 请求插件的回复检查（relay/requestplugin）会反复包裹 c.Writer，它们都
// 向下委托，因此只有最底层能看到全部写入。
type responseWriter struct {
	gin.ResponseWriter
	session *Session
}

// WrapWriter 返回带字节计数的 writer。session 为 nil 时原样返回。
func WrapWriter(writer gin.ResponseWriter, session *Session) gin.ResponseWriter {
	if writer == nil || session == nil {
		return writer
	}
	return &responseWriter{ResponseWriter: writer, session: session}
}

func (w *responseWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.session.writeClientResponse(w.Header(), b[:n])
	w.session.addWritten(int64(n))
	return n, err
}

func (w *responseWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	w.session.writeClientResponse(w.Header(), []byte(s[:n]))
	w.session.addWritten(int64(n))
	return n, err
}

// Hijack 标记 WebSocket / realtime 请求。这类连接由处理函数直接接管，
// 之后的帧不经过 ResponseWriter，报文无法采集，状态记为 ws_unsupported。
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.session.markHijacked()
	return w.ResponseWriter.Hijack()
}
