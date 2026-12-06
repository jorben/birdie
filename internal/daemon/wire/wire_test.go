package wire

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestSealRoundTrip(t *testing.T) {
	st := &State{Proto: Anthropic, Provider: "ds", Data: json.RawMessage(`{"signature":"abc"}`)}
	s := Seal(st)
	if !IsSealed(s) || strings.ContainsAny(s, "+/=") {
		t.Fatalf("%q", s)
	}
	got := Unseal(s)
	if got == nil || !got.Matches(Anthropic, "ds") || got.Matches(Anthropic, "other") || got.Matches(Chat, "ds") || string(got.Data) != `{"signature":"abc"}` {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"", "EqHk...anthropic-sig", "bd1.!!!", "bd1." + "e30"} {
		if Unseal(bad) != nil {
			t.Errorf("%q unsealed", bad)
		}
	}
	if Seal(nil) != "" {
		t.Fatal("nil state sealed")
	}
	var nilState *State
	if nilState.Matches(Chat, "x") {
		t.Fatal("nil state matches")
	}
}

func TestMemory(t *testing.T) {
	m := NewMemory(2, time.Hour)
	now := time.Now()
	m.now = func() time.Time { return now }
	p := []Part{{Kind: Thinking, State: &State{Proto: Chat, Provider: "x"}}}
	m.Put("a", p)
	m.Put("b", p)
	m.Put("c", p) // 超过上限：最早的 a 被挤掉
	if m.Get("a") != nil || m.Get("b") == nil || m.Get("c") == nil {
		t.Fatal("cap")
	}
	now = now.Add(2 * time.Hour)
	if m.Get("c") != nil {
		t.Fatal("ttl")
	}
	var nilMem *Memory
	nilMem.Put("x", p)
	if nilMem.Get("x") != nil {
		t.Fatal("nil memory")
	}
}

func TestSSEReader(t *testing.T) {
	in := ": comment\r\nevent: a\r\ndata: {\"x\":\r\ndata: 1}\r\n\r\n: ping\n\ndata: [DONE]\n\nevent: last\ndata: tail"
	r := NewSSEReader(strings.NewReader(in))
	var got []SSE
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ev)
	}
	if len(got) != 3 || got[0].Event != "a" || string(got[0].Data) != "{\"x\":\n1}" || string(got[1].Data) != "[DONE]" || got[2].Event != "last" || string(got[2].Data) != "tail" {
		t.Fatalf("%+v", got)
	}
}

func TestNormalizeEffort(t *testing.T) {
	for in, want := range map[string]string{"off": "none", "Disabled": "none", "HIGH": "high", "xhigh": "xhigh", "auto": "", "": ""} {
		if got := NormalizeEffort(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for _, n := range []int{0, 1024, 2048, 8192, 16384, 24576, 32000} {
		if back := budgetFor(effortForBudget(n)); back != n {
			t.Errorf("budget %d → %s → %d", n, effortForBudget(n), back)
		}
	}
}

// Gemini 客户端的函数调用没有 id：functionResponse 按名字和顺序配对。
func TestGeminiCallPairing(t *testing.T) {
	body := `{"contents":[
		{"role":"user","parts":[{"text":"go"}]},
		{"role":"model","parts":[{"functionCall":{"name":"read","args":{"p":"a"}}},{"functionCall":{"name":"read","args":{"p":"b"}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"read","response":{"output":"A"}}},{"functionResponse":{"name":"read","response":{"error":"no b"}}}]}]}`
	req, err := For(Gemini).ParseRequest([]byte(body), nil)
	if err != nil {
		t.Fatal(err)
	}
	calls, results := req.Messages[1].Parts, req.Messages[2].Parts
	if calls[0].ID == "" || calls[0].ID == calls[1].ID || results[0].CallID != calls[0].ID || results[1].CallID != calls[1].ID {
		t.Fatalf("%+v\n%+v", calls, results)
	}
	if results[0].Text != "A" || results[1].Text != "no b" || !results[1].IsError {
		t.Fatalf("%+v", results)
	}
}
