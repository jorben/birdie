package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/usage"
	"github.com/jorben/birdie/pkg/api"
)

// parseTime 读 from / to：RFC 3339，或按 loc 解释的日期 YYYY-MM-DD（to 是日期时包含那一整天）。
func parseTime(s string, loc *time.Location, end bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	d, err := time.ParseInLocation("2006-01-02", s, loc)
	if err != nil {
		return time.Time{}, errors.New("want RFC 3339 or YYYY-MM-DD")
	}
	if end {
		d = d.AddDate(0, 0, 1)
	}
	return d, nil
}

// parseTZ 读 tz：IANA 名字（Asia/Shanghai），或者偏移（+08:00、-05:30）。偏移给本机找不到 IANA 名字的
// 客户端用（Windows 的时区名不是 IANA 的），也给没有时区数据库的系统用。
func parseTZ(tz string) (*time.Location, error) {
	if l, err := time.LoadLocation(tz); err == nil {
		return l, nil
	}
	t, err := time.Parse("-07:00", tz)
	if err != nil {
		return nil, err
	}
	_, off := t.Zone()
	return time.FixedZone(tz, off), nil
}

// usageRange 读 tz、from、to。from 默认是 30 天前，to 默认是现在。
func usageRange(w http.ResponseWriter, r *http.Request, defaults bool) (from, to time.Time, loc *time.Location, ok bool) {
	q := r.URL.Query()
	loc = time.UTC
	if tz := q.Get("tz"); tz != "" {
		l, err := parseTZ(tz)
		if err != nil {
			writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "tz: unknown time zone "+tz+"; want an IANA name such as Asia/Shanghai or an offset such as +08:00")
			return
		}
		loc = l
	}
	var err error
	if v := q.Get("from"); v != "" {
		if from, err = parseTime(v, loc, false); err != nil {
			writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "from: "+err.Error())
			return
		}
	} else if defaults {
		from = time.Now().AddDate(0, 0, -30)
	}
	if v := q.Get("to"); v != "" {
		if to, err = parseTime(v, loc, true); err != nil {
			writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "to: "+err.Error())
			return
		}
	} else if defaults {
		to = time.Now().Add(time.Minute)
	}
	if !from.IsZero() && !to.IsZero() && !to.After(from) {
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "to must be after from")
		return
	}
	return from, to, loc, true
}

func (s *Server) usageSummary(w http.ResponseWriter, r *http.Request, c caller) {
	from, to, loc, ok := usageRange(w, r, true)
	if !ok {
		return
	}
	by := []string{"day"}
	if v := r.URL.Query().Get("by"); v != "" {
		by = nil
		for _, d := range strings.Split(v, ",") {
			d = strings.TrimSpace(d)
			if !slices.Contains(usage.Dims, d) {
				writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "by: unknown dimension "+d+" (want day, model, provider, key)")
				return
			}
			if !slices.Contains(by, d) {
				by = append(by, d)
			}
		}
	}
	sum, err := s.Usage.Summary(from, to, by, loc)
	if errors.Is(err, usage.ErrIndexing) {
		w.Header().Set("Retry-After", "2")
		writeError(w, http.StatusServiceUnavailable, api.CodeUsageIndexing, "usage is still being indexed after startup; retry shortly")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) usageRecords(w http.ResponseWriter, r *http.Request, c caller) {
	from, to, _, ok := usageRange(w, r, false)
	if !ok {
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "limit: want 1 to 1000")
			return
		}
		limit = n
	}
	recs, err := s.Usage.Records(from, to, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, recs)
}

// recordProbes 把测试连接的请求记进账本，标为探测，不计费（§6.4）。
func (s *Server) recordProbes(providerID string, res api.ProviderTestResult) {
	if s.Usage == nil {
		return
	}
	for _, k := range res.Results {
		status := k.Status
		if status == 0 && !k.OK {
			status = http.StatusBadGateway
		}
		s.Usage.Record(api.UsageRecord{T: time.Now().UTC().Add(-time.Duration(k.LatencyMs) * time.Millisecond), RouteID: "probe_" + providerID,
			Provider: providerID, ProviderKeyID: k.KeyID, Model: "(test: " + k.Method + ")", LatencyMs: k.LatencyMs,
			Status: status, Error: k.Error, Probe: true})
	}
}
