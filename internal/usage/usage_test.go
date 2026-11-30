package usage

import "testing"

func TestTokensTotal(t *testing.T) {
	tokens := Tokens{Input: 100, Output: 20, Reasoning: 5, CacheRead: 1000}
	if got := tokens.Total(); got != 1125 {
		t.Fatalf("total = %d, want 1125", got)
	}
}

func TestTokensAdd(t *testing.T) {
	var total Tokens
	total.Add(Tokens{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5})
	total.Add(Tokens{Input: 1})
	if total.Input != 2 || total.Output != 2 || total.Reasoning != 3 || total.CacheRead != 4 || total.CacheWrite != 5 {
		t.Fatalf("unexpected total: %+v", total)
	}
}

func TestWindowHelpers(t *testing.T) {
	window := Window{Percent: 0}
	if !window.HasPercent() {
		t.Fatal("zero percent should be known")
	}
	window.Percent = -1
	if window.HasPercent() {
		t.Fatal("negative percent should be unknown")
	}
	report := Report{Windows: []Window{{Unit: "percent", Percent: 10}}}
	if !report.HasUsage() {
		t.Fatal("report should have usage")
	}
}
