// Package usage 是用量账本（docs/m1/01-plan.md §4.4、W9）：每次向上游发出的尝试写一行到
// usage/YYYY-MM.jsonl（按记录时间的 UTC 月份分文件，只追加），同时在内存里按
// “15 分钟（UTC）× 模型 × provider × key”聚合。GET /usage/summary 只读聚合，不扫文件；
// 只有明细 GET /usage/records 读文件。
//
// 桶取 15 分钟：有的时区相对 UTC 偏移半小时或 45 分钟，按 tz 划分一天时桶的边界仍然对得上。
package usage

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

// Dir 是数据目录里账本的子目录名。
const Dir = "usage"

// bucket 是聚合的粒度。
const bucket = 15 * time.Minute

// ErrIndexing：启动后的聚合还没建好。
var ErrIndexing = errors.New("usage index is still being built")

type aggKey struct {
	bucket   int64 // Unix 秒 / 900
	model    string
	provider string
	key      string
}

// Ledger 是用量账本。并发安全。
type Ledger struct {
	dir string
	log *slog.Logger

	mu    sync.Mutex // 写文件
	f     *os.File
	month string

	aggMu    sync.RWMutex
	agg      map[aggKey]*api.UsageTotals
	keyNames map[string]string
	ready    atomic.Bool

	// OnRecord 在每条记录写入后调用（发 SSE），可以为 nil。
	OnRecord func(api.UsageRecord)
}

// Open 打开账本目录（不存在时创建），并截掉每个文件末尾写到一半的行（断电时可能留下）。
// 聚合要另外调用 Index 建立。
func Open(dir string, log *slog.Logger) (*Ledger, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("usage: %w", err)
	}
	l := &Ledger{dir: dir, log: log, agg: map[aggKey]*api.UsageTotals{}, keyNames: map[string]string{}}
	files, err := l.files()
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		if err := repair(filepath.Join(dir, name), log); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// files 返回账本文件名（YYYY-MM.jsonl），按月份升序。
func (l *Ledger) files() ([]string, error) {
	ents, err := os.ReadDir(l.dir)
	if err != nil {
		return nil, fmt.Errorf("usage: %w", err)
	}
	var out []string
	for _, e := range ents {
		if month, ok := strings.CutSuffix(e.Name(), ".jsonl"); ok && !e.IsDir() {
			if _, err := time.Parse("2006-01", month); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// repair 截掉最后一行不完整的部分（没有以换行结尾）。
func repair(path string, log *slog.Logger) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("usage: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return err
	}
	// 从末尾往前找最后一个换行
	const chunk = 64 << 10
	size := st.Size()
	end := size
	buf := make([]byte, chunk)
	for end > 0 {
		start := max(end-chunk, 0)
		n, err := f.ReadAt(buf[:end-start], start)
		if err != nil && err != io.EOF {
			return fmt.Errorf("usage: %w", err)
		}
		if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
			keep := start + int64(i) + 1
			if keep == size {
				return nil
			}
			log.Warn("usage ledger ends with a partial line (interrupted write); truncating it", "file", filepath.Base(path), "bytes", size-keep)
			return f.Truncate(keep)
		}
		end = start
	}
	log.Warn("usage ledger has no complete line; truncating it", "file", filepath.Base(path))
	return f.Truncate(0)
}

// Index 读一遍账本建立聚合（Daemon 启动后在后台调用）。建好之前 Summary 返回 ErrIndexing。
func (l *Ledger) Index(ctx context.Context) error {
	// 先记下各文件的大小：之后写入的记录由 Record 加进聚合，这里不重复读
	l.mu.Lock()
	files, err := l.files()
	if err != nil {
		l.mu.Unlock()
		return err
	}
	sizes := map[string]int64{}
	for _, name := range files {
		if st, err := os.Stat(filepath.Join(l.dir, name)); err == nil {
			sizes[name] = st.Size()
		}
	}
	// 已经写进文件的记录（包括 Index 之前 Record 加进聚合的）由下面重新读，所以聚合从空开始
	l.aggMu.Lock()
	l.agg, l.keyNames = map[aggKey]*api.UsageTotals{}, map[string]string{}
	l.aggMu.Unlock()
	l.mu.Unlock()

	start := time.Now()
	n := 0
	for _, name := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, err := os.Open(filepath.Join(l.dir, name))
		if err != nil {
			return fmt.Errorf("usage: %w", err)
		}
		sc := bufio.NewScanner(io.LimitReader(f, sizes[name]))
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			var r api.UsageRecord
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			l.aggMu.Lock()
			l.add(r)
			l.aggMu.Unlock()
			n++
		}
		f.Close()
	}
	l.ready.Store(true)
	l.log.Debug("usage index built", "records", n, "files", len(files), "took", time.Since(start).Round(time.Millisecond).String())
	return nil
}

// add 把一条记录加进聚合；调用方持有 aggMu 写锁。探测请求不计入（§6.4）。
func (l *Ledger) add(r api.UsageRecord) {
	if r.CallerKeyID != "" && r.CallerKeyName != "" {
		l.keyNames[r.CallerKeyID] = r.CallerKeyName
	}
	if r.Probe {
		return
	}
	k := aggKey{bucket: r.T.Unix() / int64(bucket/time.Second), model: r.Model, provider: r.Provider, key: r.CallerKeyID}
	t := l.agg[k]
	if t == nil {
		t = &api.UsageTotals{}
		l.agg[k] = t
	}
	addTotals(t, r)
}

func addTotals(t *api.UsageTotals, r api.UsageRecord) {
	t.Requests++
	if r.Status >= 400 || r.Error != "" {
		t.Errors++
	}
	t.In += int64(r.In)
	t.Out += int64(r.Out)
	t.CacheRead += int64(r.CacheRead)
	t.CacheWrite += int64(r.CacheWrite)
	t.Reasoning += int64(r.Reasoning)
	switch {
	case r.Cost != nil:
		t.Cost += *r.Cost
	case r.Status < 400 && r.Error == "" && (r.In > 0 || r.Out > 0):
		t.Unpriced++
	}
}

func mergeTotals(dst *api.UsageTotals, src *api.UsageTotals) {
	dst.Requests += src.Requests
	dst.Errors += src.Errors
	dst.In += src.In
	dst.Out += src.Out
	dst.CacheRead += src.CacheRead
	dst.CacheWrite += src.CacheWrite
	dst.Reasoning += src.Reasoning
	dst.Cost += src.Cost
	dst.Unpriced += src.Unpriced
}

// Record 追加一条记录并更新聚合。写失败只记日志：不能因为账本写不进去就让请求失败。
func (l *Ledger) Record(r api.UsageRecord) {
	if r.T.IsZero() {
		r.T = time.Now()
	}
	r.T = r.T.UTC()
	line, err := json.Marshal(r)
	if err != nil {
		l.log.Error("usage record not encoded", "err", err)
		return
	}
	line = append(line, '\n')
	l.mu.Lock()
	err = l.write(r.T, line)
	l.aggMu.Lock()
	l.add(r)
	l.aggMu.Unlock()
	l.mu.Unlock()
	if err != nil {
		l.log.Error("usage record not written", "err", err)
	}
	if l.OnRecord != nil {
		l.OnRecord(r)
	}
}

// write 把一行追加到记录时间所在月份的文件；调用方持有 mu。一行一次 write，不会和别的行交错。
func (l *Ledger) write(t time.Time, line []byte) error {
	month := t.Format("2006-01")
	if l.f == nil || l.month != month {
		if l.f != nil {
			_ = l.f.Close()
			l.f = nil
		}
		f, err := os.OpenFile(filepath.Join(l.dir, month+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		l.f, l.month = f, month
	}
	_, err := l.f.Write(line)
	return err
}

// Close 把文件刷到磁盘并关闭（Daemon 退出时，§4.5）。
func (l *Ledger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Sync()
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	l.f = nil
	return err
}

// Dims 是 Summary 可以组合的维度。
var Dims = []string{"day", "model", "provider", "key"}

// Summary 汇总 [from, to) 内的用量，按 by 里的维度分组；day 按 loc 划分。只读内存聚合。
func (l *Ledger) Summary(from, to time.Time, by []string, loc *time.Location) (api.UsageSummary, error) {
	if !l.ready.Load() {
		return api.UsageSummary{}, ErrIndexing
	}
	has := func(d string) bool { return slices.Contains(by, d) }
	lo, hi := from.Unix()/int64(bucket/time.Second), (to.Unix()+int64(bucket/time.Second)-1)/int64(bucket/time.Second)
	rows := map[api.UsageRow]*api.UsageTotals{}
	var total api.UsageTotals
	l.aggMu.RLock()
	for k, t := range l.agg {
		if k.bucket < lo || k.bucket >= hi {
			continue
		}
		var row api.UsageRow
		if has("day") {
			row.Day = time.Unix(k.bucket*int64(bucket/time.Second), 0).In(loc).Format("2006-01-02")
		}
		if has("model") {
			row.Model = k.model
		}
		if has("provider") {
			row.Provider = k.provider
		}
		if has("key") {
			row.KeyID, row.KeyName = k.key, l.keyNames[k.key]
		}
		acc := rows[row]
		if acc == nil {
			acc = &api.UsageTotals{}
			rows[row] = acc
		}
		mergeTotals(acc, t)
		mergeTotals(&total, t)
	}
	l.aggMu.RUnlock()
	out := api.UsageSummary{From: from.UTC(), To: to.UTC(), TZ: loc.String(), By: nonNil(by), Rows: []api.UsageRow{}, Total: total}
	for row, t := range rows {
		row.UsageTotals = *t
		out.Rows = append(out.Rows, row)
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if a.Day != b.Day {
			return a.Day < b.Day
		}
		if a.Cost != b.Cost {
			return a.Cost > b.Cost
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return a.KeyID < b.KeyID
	})
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Records 返回 [from, to) 内的明细，新的在前，一页最多 limit 条。cursor 是上一页的 NextCursor，
// 格式是 YYYY-MM:N：从那个文件的第 N 行之前接着往前读。from、to 为零值时不限。
func (l *Ledger) Records(from, to time.Time, cursor string, limit int) (api.UsageRecords, error) {
	out := api.UsageRecords{Records: []api.UsageRecord{}}
	if limit <= 0 {
		limit = 100
	}
	files, err := l.files()
	if err != nil {
		return out, err
	}
	curMonth, curLine := "", -1
	if cursor != "" {
		m, n, ok := strings.Cut(cursor, ":")
		v, err := strconv.Atoi(n)
		if !ok || err != nil || v < 0 {
			return out, fmt.Errorf("invalid cursor %q", cursor)
		}
		curMonth, curLine = m, v
	}
	for i := len(files) - 1; i >= 0; i-- {
		month := strings.TrimSuffix(files[i], ".jsonl")
		if curMonth != "" && month > curMonth {
			continue
		}
		if mt, _ := time.Parse("2006-01", month); (!to.IsZero() && !mt.Before(to)) || (!from.IsZero() && mt.AddDate(0, 1, 0).Before(from)) {
			continue
		}
		lines, err := readLines(filepath.Join(l.dir, files[i]))
		if err != nil {
			return out, err
		}
		startAt := len(lines)
		if month == curMonth && curLine >= 0 {
			startAt = min(curLine, len(lines))
		}
		for j := startAt - 1; j >= 0; j-- {
			var r api.UsageRecord
			if json.Unmarshal(lines[j], &r) != nil {
				continue
			}
			if (!from.IsZero() && r.T.Before(from)) || (!to.IsZero() && !r.T.Before(to)) {
				continue
			}
			if len(out.Records) == limit {
				out.NextCursor = month + ":" + strconv.Itoa(j+1)
				return out, nil
			}
			out.Records = append(out.Records, r)
		}
	}
	return out, nil
}

func readLines(path string) ([][]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out [][]byte
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			break // 正在写的不完整的行
		}
		if i > 0 {
			out = append(out, b[:i])
		}
		b = b[i+1:]
	}
	return out, nil
}

// Ready 报告聚合是否已经建好。
func (l *Ledger) Ready() bool { return l.ready.Load() }

// Cutoff 是保留 months 个月（含当月，按 UTC 月份）时最早保留的时刻；months 为 0 时为零值（一直保留）。
func Cutoff(now time.Time, months int) time.Time {
	if months <= 0 {
		return time.Time{}
	}
	n := now.UTC()
	return time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1-months, 0)
}

// Prune 删掉保留期以前的账本文件和聚合（用量保留月数，GET/PUT /settings）。账本按 UTC 月份分文件，
// 所以按整月删。返回删掉的文件名。
func (l *Ledger) Prune(now time.Time, months int) ([]string, error) {
	cut := Cutoff(now, months)
	if cut.IsZero() {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	files, err := l.files()
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, name := range files {
		mt, _ := time.Parse("2006-01", strings.TrimSuffix(name, ".jsonl"))
		if !mt.Before(cut) {
			continue
		}
		if l.f != nil && l.month == mt.Format("2006-01") {
			_ = l.f.Close()
			l.f = nil
		}
		if err := os.Remove(filepath.Join(l.dir, name)); err != nil {
			return removed, fmt.Errorf("usage: %w", err)
		}
		removed = append(removed, name)
	}
	edge := cut.Unix() / int64(bucket/time.Second)
	l.aggMu.Lock()
	for k := range l.agg {
		if k.bucket < edge {
			delete(l.agg, k)
		}
	}
	l.aggMu.Unlock()
	if len(removed) > 0 {
		l.log.Info("usage ledger pruned", "kept from", cut.Format("2006-01"), "removed", strings.Join(removed, ", "))
	}
	return removed, nil
}

// RunRetention 在聚合建好之后按 months() 清理一次，之后每 6 小时一次，直到 ctx 结束。
func (l *Ledger) RunRetention(ctx context.Context, months func() int) {
	for {
		if l.Ready() {
			if _, err := l.Prune(time.Now(), months()); err != nil {
				l.log.Warn("usage ledger not pruned", "err", err)
			}
		}
		wait := 6 * time.Hour
		if !l.Ready() {
			wait = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
