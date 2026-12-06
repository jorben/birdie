package wire

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// SSE 是一个 Server-Sent Event。注释行（": ping"）不算事件。
type SSE struct {
	Event string
	Data  []byte
}

// SSEReader 逐个读 SSE 事件。
type SSEReader struct {
	br *bufio.Reader
}

// maxLine 是一行的上限：图片的 base64 可能整段放在一行里。
const maxLine = 64 << 20

// NewSSEReader 包装 r。
func NewSSEReader(r io.Reader) *SSEReader {
	return &SSEReader{br: bufio.NewReaderSize(r, 64<<10)}
}

// Next 返回下一个事件；读完时返回 io.EOF。
func (s *SSEReader) Next() (SSE, error) {
	var ev SSE
	var data bytes.Buffer
	has := false
	for {
		line, err := s.readLine()
		if err != nil {
			if err == io.EOF && has {
				ev.Data = data.Bytes()
				return ev, nil
			}
			return SSE{}, err
		}
		if len(line) == 0 {
			if has {
				ev.Data = data.Bytes()
				return ev, nil
			}
			continue
		}
		if line[0] == ':' {
			continue
		}
		field, value, _ := strings.Cut(string(line), ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			ev.Event = value
			has = true
		case "data":
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(value)
			has = true
		}
	}
}

func (s *SSEReader) readLine() ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := s.br.ReadLine()
		if err != nil {
			if err == io.EOF && len(buf) > 0 {
				return buf, nil
			}
			return nil, err
		}
		if !isPrefix && buf == nil {
			return chunk, nil
		}
		buf = append(buf, chunk...)
		if len(buf) > maxLine {
			return nil, io.ErrShortBuffer
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

// SSEWriter 写 SSE 并在每个事件后 flush（docs/m1/01-plan.md §7.6）。
type SSEWriter struct {
	w       http.ResponseWriter
	started bool
	// Array：写成 JSON 数组流而不是 SSE（Gemini 的 streamGenerateContent 不带 alt=sse 时），
	// 结束时要调用 Close
	Array bool
	n     int
	// Wrote 在第一次写出内容时调用（记首字节耗时）
	Wrote func()
}

// NewSSEWriter 包装 w；第一次写入时才发响应头。
func NewSSEWriter(w http.ResponseWriter) *SSEWriter { return &SSEWriter{w: w} }

// Started 报告是否已经向客户端写出了内容。
func (s *SSEWriter) Started() bool { return s.started }

func (s *SSEWriter) start() {
	if s.started {
		return
	}
	s.started = true
	SetStreamHeaders(s.w.Header())
	if s.Array {
		s.w.Header().Set("Content-Type", "application/json")
	}
	s.w.WriteHeader(http.StatusOK)
	if s.Wrote != nil {
		s.Wrote()
	}
}

// SetStreamHeaders 设流式响应的头（经反向代理时不缓冲）。
func SetStreamHeaders(h http.Header) {
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	h.Del("Content-Length")
}

// Event 写一个事件：event 为空时只有 data 行。v 是要编成 JSON 的值，或已经是 []byte / json.RawMessage。
func (s *SSEWriter) Event(event string, v any) error {
	s.start()
	var data []byte
	switch d := v.(type) {
	case []byte:
		data = d
	case json.RawMessage:
		data = d
	case string:
		data = []byte(d)
	default:
		data = mustJSON(v)
	}
	var b bytes.Buffer
	if s.Array {
		if s.n == 0 {
			b.WriteByte('[')
		} else {
			b.WriteString(",\r\n")
		}
		s.n++
		b.Write(data)
		if _, err := s.w.Write(b.Bytes()); err != nil {
			return err
		}
		Flush(s.w)
		return nil
	}
	if event != "" {
		b.WriteString("event: ")
		b.WriteString(event)
		b.WriteByte('\n')
	}
	b.WriteString("data: ")
	b.Write(data)
	b.WriteString("\n\n")
	if _, err := s.w.Write(b.Bytes()); err != nil {
		return err
	}
	Flush(s.w)
	return nil
}

// Close 结束 JSON 数组流；SSE 不需要。
func (s *SSEWriter) Close() {
	if !s.Array {
		return
	}
	if s.n == 0 {
		s.start()
		_, _ = s.w.Write([]byte("["))
	}
	_, _ = s.w.Write([]byte("]"))
	Flush(s.w)
}

// Flush 立即把已写的内容发给客户端。
func Flush(w http.ResponseWriter) {
	_ = http.NewResponseController(w).Flush()
}
