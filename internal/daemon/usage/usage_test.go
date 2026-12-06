package usage

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

var quiet = slog.New(slog.DiscardHandler)

func open(t *testing.T, dir string) *Ledger {
	t.Helper()
	l, err := Open(dir, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func cost(v float64) *float64 { return &v }

func rec(ts string, model, key string, in, out int, c *float64) api.UsageRecord {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		panic(err)
	}
	return api.UsageRecord{T: t, RouteID: "rt_" + ts, CallerKeyID: key, CallerKeyName: "name-" + key, Provider: "ds", Model: model, In: in, Out: out, Cost: c, Status: 200}
}

func TestRecordAndSummary(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	var published []api.UsageRecord
	l.OnRecord = func(r api.UsageRecord) { published = append(published, r) }
	if _, err := l.Summary(time.Time{}, time.Now(), []string{"day"}, time.UTC); !errors.Is(err, ErrIndexing) {
		t.Fatalf("before Index: %v", err)
	}
	// Index 之前写的记录也算一次，不重复
	l.Record(rec("2026-12-05T10:00:00Z", "m1", "k1", 100, 10, cost(0.5)))
	if err := l.Index(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.Record(rec("2026-12-05T23:50:00Z", "m1", "k1", 200, 20, cost(1)))
	l.Record(rec("2026-12-06T00:10:00Z", "m2", "k2", 300, 30, nil)) // 未计价
	fail := rec("2026-12-06T01:00:00Z", "m2", "k2", 0, 0, nil)
	fail.Status, fail.Error = 429, "slow down"
	l.Record(fail)
	probe := rec("2026-12-06T02:00:00Z", "(test: models)", "", 0, 0, nil)
	probe.Probe = true
	l.Record(probe)
	if len(published) != 5 {
		t.Fatalf("published %d", len(published))
	}

	from, _ := time.Parse(time.RFC3339, "2026-12-01T00:00:00Z")
	to, _ := time.Parse(time.RFC3339, "2026-12-31T00:00:00Z")
	sum, err := l.Summary(from, to, []string{"day"}, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Rows) != 2 || sum.Rows[0].Day != "2026-12-05" || sum.Rows[0].Requests != 2 || sum.Rows[0].In != 300 || math.Abs(sum.Rows[0].Cost-1.5) > 1e-9 {
		t.Fatalf("UTC days: %+v", sum.Rows)
	}
	if d2 := sum.Rows[1]; d2.Requests != 2 || d2.Errors != 1 || d2.Unpriced != 1 || d2.Cost != 0 {
		t.Fatalf("day 2: %+v", d2)
	}
	if sum.Total.Requests != 4 { // 探测请求不计入
		t.Fatalf("total %+v", sum.Total)
	}
	// 按 Asia/Shanghai（+8）：UTC 12-05 23:50 的那条在当地是 12-06 07:50，归到 12-06
	sh, _ := time.LoadLocation("Asia/Shanghai")
	sum, _ = l.Summary(from, to, []string{"day"}, sh)
	if len(sum.Rows) != 2 || sum.Rows[0].Day != "2026-12-05" || sum.Rows[0].Requests != 1 || sum.Rows[1].Day != "2026-12-06" || sum.Rows[1].Requests != 3 {
		t.Fatalf("shanghai: %+v", sum.Rows)
	}
	sum, _ = l.Summary(from, to, []string{"day", "model"}, sh)
	if len(sum.Rows) != 3 {
		t.Fatalf("shanghai by day and model: %+v", sum.Rows)
	}
	// 按 key：带名字
	sum, _ = l.Summary(from, to, []string{"key"}, time.UTC)
	if len(sum.Rows) != 2 || sum.Rows[0].KeyName == "" {
		t.Fatalf("by key %+v", sum.Rows)
	}
}

// 偏移半小时和 45 分钟的时区：15 分钟的桶边界和当地的零点对得上。
func TestOddOffsets(t *testing.T) {
	// 时区只从 tz 参数取：进程的本地时区换成 +05:45 也不影响按 UTC 的汇总（docs/m1/03-lessons.md §6 第 6 条）
	local := time.Local
	time.Local, _ = time.LoadLocation("Asia/Kathmandu")
	t.Cleanup(func() { time.Local = local })
	l := open(t, t.TempDir())
	l.Index(context.Background())
	// Asia/Kolkata 是 +05:30：UTC 18:29 是当地 23:59（12-05），18:30 是 00:00（12-06）
	l.Record(rec("2026-12-05T18:29:00Z", "m", "k", 1, 1, nil))
	l.Record(rec("2026-12-05T18:30:00Z", "m", "k", 2, 2, nil))
	// Asia/Kathmandu 是 +05:45：UTC 18:14 是当地 23:59，18:15 是 00:00
	l.Record(rec("2026-12-07T18:14:00Z", "m", "k", 4, 4, nil))
	l.Record(rec("2026-12-07T18:15:00Z", "m", "k", 8, 8, nil))
	from, _ := time.Parse(time.RFC3339, "2026-12-01T00:00:00Z")
	to := from.AddDate(0, 1, 0)
	check := func(tz string, want map[string]int64) {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			t.Fatal(err)
		}
		sum, _ := l.Summary(from, to, []string{"day"}, loc)
		got := map[string]int64{}
		for _, r := range sum.Rows {
			got[r.Day] = r.In
		}
		for d, n := range want {
			if got[d] != n {
				t.Errorf("%s: %s has %d, want %d (all %v)", tz, d, got[d], n, got)
			}
		}
	}
	check("UTC", map[string]int64{"2026-12-05": 3, "2026-12-07": 12})
	check("Asia/Kolkata", map[string]int64{"2026-12-05": 1, "2026-12-06": 2})
	check("Asia/Kathmandu", map[string]int64{"2026-12-07": 4, "2026-12-08": 8})
}

// 汇总只读内存聚合：建好之后把账本文件删掉，汇总不变；重启后从文件重建。
func TestSummaryDoesNotReadFiles(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	l.Index(context.Background())
	l.Record(rec("2026-12-05T10:00:00Z", "m", "k", 10, 1, nil))
	l.Close()
	l2 := open(t, dir)
	l2.Index(context.Background())
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(files) != 1 || filepath.Base(files[0]) != "2026-12.jsonl" {
		t.Fatalf("files %v", files)
	}
	os.Remove(files[0])
	sum, err := l2.Summary(time.Time{}, time.Now().AddDate(1, 0, 0), nil, time.UTC)
	if err != nil || sum.Total.Requests != 1 || sum.Total.In != 10 {
		t.Fatalf("%+v %v", sum.Total, err)
	}
}

// 写到一半断电：最后一行不完整，启动时截掉，之前的记录不受影响。
func TestRepairPartialLine(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	l.Record(rec("2026-12-05T10:00:00Z", "m", "k", 10, 1, nil))
	l.Close()
	path := filepath.Join(dir, "2026-12.jsonl")
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"t":"2026-12-05T11:00:00Z","model":"half`)
	f.Close()
	l2 := open(t, dir)
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "half") || !strings.HasSuffix(string(b), "\n") {
		t.Fatalf("not repaired: %q", b)
	}
	l2.Index(context.Background())
	l2.Record(rec("2026-12-05T12:00:00Z", "m", "k", 20, 2, nil))
	sum, _ := l2.Summary(time.Time{}, time.Now().AddDate(1, 0, 0), nil, time.UTC)
	if sum.Total.Requests != 2 || sum.Total.In != 30 {
		t.Fatalf("%+v", sum.Total)
	}
}

// 明细：新的在前，跨月份文件的游标分页，时间范围。
func TestRecordsPaging(t *testing.T) {
	l := open(t, t.TempDir())
	for i, ts := range []string{"2026-11-30T23:00:00Z", "2026-12-01T01:00:00Z", "2026-12-02T01:00:00Z", "2026-12-03T01:00:00Z", "2027-01-01T00:00:00Z"} {
		l.Record(rec(ts, "m", "k", i, 0, nil))
	}
	var all []int
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		page, err := l.Records(time.Time{}, time.Time{}, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Records {
			all = append(all, r.In)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(all) != 5 || all[0] != 4 || all[4] != 0 {
		t.Fatalf("pages %v", all)
	}
	from, _ := time.Parse(time.RFC3339, "2026-12-01T00:00:00Z")
	to, _ := time.Parse(time.RFC3339, "2026-12-03T00:00:00Z")
	page, _ := l.Records(from, to, "", 100)
	if len(page.Records) != 2 || page.Records[0].In != 2 || page.Records[1].In != 1 {
		t.Fatalf("range %+v", page.Records)
	}
	if _, err := l.Records(time.Time{}, time.Time{}, "garbage", 10); err == nil {
		t.Fatal("bad cursor accepted")
	}
}

// 保留期：按 UTC 整月删账本文件和聚合，当月永远保留；0 表示一直保留。
func TestPrune(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	l.Index(context.Background())
	for _, ts := range []string{"2026-09-15T00:00:00Z", "2026-10-31T23:59:00Z", "2026-11-01T00:00:00Z", "2026-12-05T00:00:00Z"} {
		l.Record(rec(ts, "m", "k", 1, 1, nil))
	}
	now, _ := time.Parse(time.RFC3339, "2026-12-06T08:00:00Z")
	if c := Cutoff(now, 2); c.Format(time.RFC3339) != "2026-11-01T00:00:00Z" || !Cutoff(now, 0).IsZero() {
		t.Fatalf("cutoff %v", c)
	}
	if removed, _ := l.Prune(now, 0); len(removed) != 0 {
		t.Fatal("0 months pruned something")
	}
	removed, err := l.Prune(now, 2)
	if err != nil || strings.Join(removed, ",") != "2026-09.jsonl,2026-10.jsonl" {
		t.Fatalf("%v %v", removed, err)
	}
	sum, _ := l.Summary(time.Time{}, now.AddDate(1, 0, 0), nil, time.UTC)
	if sum.Total.Requests != 2 {
		t.Fatalf("aggregate kept %d", sum.Total.Requests)
	}
	// 当月的文件还能接着写
	l.Record(rec("2026-12-06T07:00:00Z", "m", "k", 1, 1, nil))
	if files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl")); len(files) != 2 {
		t.Fatalf("%v", files)
	}
	if removed, _ := l.Prune(now, 1); strings.Join(removed, ",") != "2026-11.jsonl" {
		t.Fatalf("1 month: %v", removed)
	}
}
