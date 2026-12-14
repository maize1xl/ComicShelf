package main

import (
	"crypto/rand"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

var liveLogs = logWindow{epoch: rand.Text()}

type logEntry struct {
	Category string           `json:"category"`
	Actor    string           `json:"actor,omitempty"`
	Device   string           `json:"device,omitempty"`
	ID       uint64           `json:"id"`
	Time     time.Time        `json:"time"`
	Level    string           `json:"level"`
	Msg      string           `json:"msg"`
	Task     string           `json:"task_id,omitempty"`
	Trigger  string           `json:"trigger,omitempty"`
	Note     string           `json:"note,omitempty"`
	Counts   map[string]int64 `json:"counts,omitempty"`
}

type logWindow struct {
	mu    sync.Mutex
	epoch string
	last  uint64
	rows  [300]logEntry
}

// Accept only known application events and numeric statistics. Never retain raw stderr.
func (w *logWindow) Write(p []byte) (int, error) {
	var event struct {
		Time    time.Time      `json:"time"`
		Level   string         `json:"level"`
		Msg     string         `json:"msg"`
		Task    string         `json:"task_id"`
		Trigger string         `json:"trigger"`
		Note    string         `json:"note"`
		Result  map[string]any `json:"result"`
	}
	if json.Unmarshal(p, &event) != nil {
		return len(p), nil
	}
	switch event.Msg {
	case "后台校验暂未完成", "ComicShelf", "启动失败", "任务队列暂不可用", "扫描解析异常，保留上次索引", "无法更新扫描状态", "资源库扫描解析完成，开始提交索引", "收到资源库扫描请求", "资源库扫描已取消", "已请求取消资源库扫描", "收到资源库扫描重试请求", "资源库扫描进度", "扫描任务续期失败", "开始扫描资源库", "无法开启扫描收尾事务", "无法锁定扫描任务队列", "无法持久化任务结果", "无法确认扫描结果，任务可能已被接管", "资源库扫描完成", "资源库扫描失败", "资源库扫描中断，等待恢复":
	default:
		return len(p), nil
	}
	if event.Level != "INFO" && event.Level != "WARN" && event.Level != "ERROR" {
		return len(p), nil
	}
	row := logEntry{Category: "扫描", Time: event.Time, Level: event.Level, Msg: event.Msg, Counts: map[string]int64{}}
	if row.Msg == "ComicShelf" || row.Msg == "启动失败" {
		row.Category = "系统"
	}
	if row.Msg == "ComicShelf" {
		row.Msg = "ComicShelf 已启动"
	}
	if validUUID(event.Task) {
		row.Task = event.Task
	}
	switch event.Trigger {
	case "manual", "retry", "watch", "schedule", "pt":
		row.Trigger = event.Trigger
	}
	switch event.Note {
	case "权限不足，请检查容器用户的目录遍历和文件读取权限", "目录或文件不存在，请检查挂载及扫描期间的文件变动", "目录不可用，请检查挂载状态和存储连接", "扫描中断，保留上次索引", "扫描解析异常，保留上次索引", "扫描中断或已取消，保留上次索引", "扫描超时，保留上次索引", "连续 30 分钟没有扫描进展，可重试并复用已保存的批次", "无法读取或保存扫描批次，请检查数据库连接和任务状态", "解析中断或超出预算，保留上次索引", "未发现支持的漫画文件，保留上次索引", "任务已取消或无法续期，保留上次索引", "索引提交失败，保留上次索引":
		row.Note = event.Note
	}
	var raw map[string]any
	if json.Unmarshal(p, &raw) != nil {
		return len(p), nil
	}
	for _, key := range []string{"files", "sources", "total_sources", "pages", "issues", "reused", "elapsed_ms", "batches", "saved", "hashed_bytes", "attempt"} {
		n, ok := raw[key].(float64)
		if !ok {
			n, ok = event.Result[key].(float64)
		}
		if ok {
			row.Counts[key] = int64(n)
		}
	}
	w.add(row)
	return len(p), nil
}
func (w *logWindow) add(row logEntry) {
	w.mu.Lock()
	w.last++
	row.ID = w.last
	w.rows[(row.ID-1)%uint64(len(w.rows))] = row
	w.mu.Unlock()
	if w == &liveLogs {
		select {
		case historyQueue <- row:
		default:
			missedEvents.Add(1)
		}
	}
}

func (w *logWindow) serve(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if c.GetString("role") != "admin" || c.GetBool("token") {
		fail(c, 403, "仅系统管理员登录后可查看实时日志")
		return
	}
	after, _ := strconv.ParseUint(c.Query("after"), 10, 64)
	w.mu.Lock()
	last := w.last
	reset := c.Query("epoch") != w.epoch || after > last || last-after > uint64(len(w.rows))
	if reset {
		after = 0
		if last > uint64(len(w.rows)) {
			after = last - uint64(len(w.rows))
		}
	}
	rows := make([]logEntry, 0, last-after)
	for i := after; i < last; i++ {
		rows = append(rows, w.rows[i%uint64(len(w.rows))])
	}
	w.mu.Unlock()
	c.JSON(200, gin.H{"epoch": w.epoch, "last": last, "reset": reset, "items": rows})
}
