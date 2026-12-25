package panereaders

// Usage-limit cases ported with the reader from alma's pane_health_test.go.

import (
	"strings"
	"testing"
	"time"
)

func TestParseScreenUsageLimitCodex(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, loc)

	screen := "" +
		"› refactor the model picker\n" +
		"\n" +
		"■ You've hit your usage limit. Upgrade to Plus to continue using Codex\n" +
		"(https://chatgpt.com/explore/plus), or try again at 3:06 PM.\n" +
		"\n" +
		"› \n"

	ul := ParseScreenUsageLimit(screen, now)
	if ul == nil {
		t.Fatalf("expected Codex usage limit to be detected")
	}
	if ul.ResetText != "3:06 PM" {
		t.Errorf("ResetText = %q, want %q", ul.ResetText, "3:06 PM")
	}
	wantAt := time.Date(2026, 12, 15, 15, 6, 0, 0, loc).UnixMilli()
	if ul.ResetAt != wantAt {
		t.Errorf("ResetAt = %d (%v), want %d (%v)", ul.ResetAt, time.UnixMilli(ul.ResetAt).In(loc), wantAt, time.UnixMilli(wantAt).In(loc))
	}
}

func TestParseScreenUsageLimitIgnoresNormalProse(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	screen := "" +
		"› explain how usage limit detection works\n" +
		"\n" +
		"Alma checks for usage limit banners at the end of a turn and parses\n" +
		"the reset timestamp so the user can schedule a retry.\n" +
		"\n" +
		"› \n"
	if ul := ParseScreenUsageLimit(screen, now); ul != nil {
		t.Fatalf("ordinary prose must not trigger usage limit: got %+v", ul)
	}
}

func TestTranscriptUsageLimitClaudeAndPi(t *testing.T) {
	now := time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC)

	claudeLines := []string{
		`{"type":"user","message":{"role":"user","content":"run tests"}}`,
		`{"type":"assistant","isApiErrorMessage":true,"apiError":"usage_limit_reached","error":"rate_limit","apiErrorStatus":429,"quotaLimits":{"status":"rejected","resetsAt":1797282000},"message":{"model":"<synthetic>","role":"assistant","content":[{"type":"text","text":"You've hit your weekly limit · resets 5am (Asia/Shanghai)"}]}}`,
	}
	ul := TranscriptUsageLimit("claude", claudeLines, now)
	if ul == nil {
		t.Fatalf("expected Claude synthetic usage limit")
	}
	if ul.ResetAt != 1797282000*1000 {
		t.Errorf("ResetAt = %d, want %d", ul.ResetAt, int64(1797282000)*1000)
	}

	// Once a subsequent user prompt arrives, the old usage limit clears.
	claudeAfter := append(append([]string(nil), claudeLines...), `{"type":"user","message":{"role":"user","content":"continue"}}`)
	if got := TranscriptUsageLimit("claude", claudeAfter, now); got != nil {
		t.Fatalf("expected limit to clear after new user message, got %+v", got)
	}

	// pi/omp error stopReason with 429 rate limit.
	piLines := []string{
		`{"type":"message","message":{"role":"user","content":"hello"}}`,
		`{"type":"message","message":{"role":"assistant","stopReason":"error","errorMessage":"429 Rate limit exceeded, try again in 15 minutes"}}`,
	}
	piUL := TranscriptUsageLimit("pi", piLines, now)
	if piUL == nil || piUL.ResetAt <= now.UnixMilli() {
		t.Fatalf("expected pi rate limit with future ResetAt, got %+v", piUL)
	}
}

func TestParseUsageLimitFormatsAndWindowKinds(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 45, 0, 0, time.UTC)

	raw := "API Error: Request rejected (429) · mini-magpie: Claude Code: You've hit your weekly limit · resets Dec 19 at 3pm (America/Los_Angeles) (out of its allowance: not asked again before Dec 19 15:00 UTC-8) (HTTP 429, rate_limit_error)"
	ul := ParseUsageLimitText(raw, now, true)
	if ul == nil {
		t.Fatalf("expected 429 usage limit parsed")
	}
	wantAt := time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC).UnixMilli()
	if ul.ResetAt != wantAt {
		t.Errorf("ResetAt = %v, want %v", time.UnixMilli(ul.ResetAt).UTC(), time.UnixMilli(wantAt).UTC())
	}
	if ul.WindowKind != UsageLimitWindowWeekly {
		t.Errorf("WindowKind = %q, want %q", ul.WindowKind, UsageLimitWindowWeekly)
	}

	allowance := ParseUsageLimitText("(out of its allowance: not asked again before Dec 19 15:00 UTC-8)", now, false)
	if allowance == nil || allowance.ResetAt != wantAt {
		t.Fatalf("out of its allowance = %+v, want ResetAt=%d", allowance, wantAt)
	}

	if _, at := ParseResetTime("resets Dec 19, at 3:30pm (UTC-8)", now); at != time.Date(2026, 12, 19, 23, 30, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("Dec 19, at 3:30pm = %v", time.UnixMilli(at).UTC())
	}
	if _, at := ParseResetTime("available again on Dec 19 at 15:00 UTC-8", now); at != wantAt {
		t.Errorf("available again on Dec 19 at 15:00 = %v", time.UnixMilli(at).UTC())
	}

	if txt, at := ParseResetTime("Rate limit reached, resets in 4d 3h 20m", now); at != now.Add(4*24*time.Hour+3*time.Hour+20*time.Minute).UnixMilli() {
		t.Errorf("resets in 4d 3h 20m = %v", time.UnixMilli(at).UTC())
	} else if !strings.Contains(txt, "Dec 21") {
		t.Errorf("expected multi-day ResetText with date, got %q", txt)
	}
	if _, at := ParseResetTime("resets in 2 days", now); at != now.Add(48*time.Hour).UnixMilli() {
		t.Errorf("resets in 2 days = %v", time.UnixMilli(at).UTC())
	}
	if txt, at := ParseResetTime("Retry-After: 2d", now); at != now.Add(48*time.Hour).UnixMilli() || !strings.Contains(txt, "Dec 19") {
		t.Errorf("Retry-After 2d = (%q, %v)", txt, time.UnixMilli(at).UTC())
	}
	if _, at := ParseResetTime("resets in 10 months", now); at != 0 {
		t.Errorf("resets in 10 months must not parse as 10m, got %v", time.UnixMilli(at).UTC())
	}

	multi := ParseUsageLimitText("You've hit your 5-hour limit (resets in 2h) and weekly limit · resets Dec 19 at 3pm (America/Los_Angeles)", now, true)
	if multi == nil || multi.ResetAt != wantAt || multi.WindowKind != UsageLimitWindowWeekly {
		t.Fatalf("multi-reset = %+v, want ResetAt=%d weekly", multi, wantAt)
	}

	if _, at := ParseResetTime("resets Dec 16 at 3pm UTC", now); at != time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("recently expired Dec 16 = %v, want 2026-12-16", time.UnixMilli(at).UTC())
	}
	dec28 := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	if _, at := ParseResetTime("resets Jan 2 at 3pm UTC", dec28); at != time.Date(2027, 1, 2, 15, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("year-end rollover Jan 2 = %v, want 2027-01-02", time.UnixMilli(at).UTC())
	}
	jan2 := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	if _, at := ParseResetTime("resets Dec 30 at 3pm UTC", jan2); at != time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("new-year stale Dec 30 = %v, want 2026-12-30", time.UnixMilli(at).UTC())
	}

	expiredSec := now.Add(-2 * time.Hour).Unix()
	if _, at := ParseResetTime(`{"resets_at":`+formatJSNumber(float64(expiredSec))+`}`, now); at != expiredSec*1000 {
		t.Errorf("expired JSON resets_at = %d, want %d", at, expiredSec*1000)
	}

	if got := ParseUsageLimitWindowKind("5-hour limit, daily limit, weekly limit, monthly limit"); got != UsageLimitWindowMonthly {
		t.Errorf("precedence = %q, want monthly", got)
	}
	if got := ParseUsageLimitWindowKind("Rate limit exceeded, resets in 4d 5h"); got != "" {
		t.Errorf("reset duration 5h must not match window_kind, got %q", got)
	}
	k1 := (&UsageLimitInfo{Message: "Rate   limit\n exceeded  "}).IncidentKey()
	k2 := (&UsageLimitInfo{Message: "rate limit exceeded"}).IncidentKey()
	if k1 != k2 || k1 != "msg:rate limit exceeded" {
		t.Errorf("IncidentKey normalization: %q vs %q", k1, k2)
	}
}

func TestParseResetTimeFormatsAndBillingQuota(t *testing.T) {
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)

	if txt, at := ParseResetTime("You've hit your usage limit · resets 11:30am (America/Los_Angeles)", now); at == 0 {
		t.Errorf("expected IANA TZ reset time, got 0 (%q)", txt)
	} else {
		want := time.Date(2026, 12, 15, 19, 30, 0, 0, time.UTC).UnixMilli()
		if at != want {
			t.Errorf("IANA TZ ResetAt = %v, want %v", time.UnixMilli(at).UTC(), time.UnixMilli(want).UTC())
		}
	}

	if _, at := ParseResetTime("Rate limit exceeded; resets in 2h 15m", now); at != now.Add(2*time.Hour+15*time.Minute).UnixMilli() {
		t.Errorf("relative reset = %v, want +2h15m", time.UnixMilli(at).UTC())
	}

	if _, at := ParseResetTime("429 Too Many Requests\nRetry-After: 120", now); at != now.Add(2*time.Minute).UnixMilli() {
		t.Errorf("Retry-After seconds = %v, want +2m", time.UnixMilli(at).UTC())
	}
	if _, at := ParseResetTime("Retry-After: Wed, 16 Dec 2026 02:00:00 GMT", now); at != time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("Retry-After HTTP date = %v", time.UnixMilli(at).UTC())
	}

	if _, at := ParseResetTime("Quota resets at 2026-12-16T04:00:00Z", now); at != time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("ISO reset = %v", time.UnixMilli(at).UTC())
	}

	billing := &UsageLimitInfo{Message: "Insufficient quota: please check your billing and add credits"}
	if !IsBillingQuotaWithoutReset(billing) {
		t.Errorf("expected billing exhaustion without reset to be flagged")
	}
	billingWithReset := &UsageLimitInfo{Message: billing.Message, ResetAt: now.Add(time.Hour).UnixMilli()}
	if IsBillingQuotaWithoutReset(billingWithReset) {
		t.Errorf("billing message with explicit ResetAt should still allow auto-resume")
	}
}
