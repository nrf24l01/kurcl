package nodes

import (
	"strings"
	"testing"
	"time"

	"github.com/Technik12345/kurcl/internal/tui/fixtures"
	"github.com/Technik12345/kurcl/internal/tui/keymap"
	"github.com/Technik12345/kurcl/internal/tui/pages"
	"github.com/Technik12345/kurcl/internal/tui/theme"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

// TestCheckReasonStyleFollowsOutcome proves a reason attached to a check uses
// the check's semantic outcome, not an unconditional danger style. A fallback
// that was NOT_NEEDED because the primary succeeded is explanatory text, while
// an actual FAIL remains danger. No-color output contains no ANSI at all.
func TestCheckReasonStyleFollowsOutcome(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	summary := viewmodel.NodeView{
		ID: "n1", Name: "Node 1", Enabled: true,
		Health: viewmodel.HealthHealthy, Eligibility: viewmodel.EligibilityEligible,
		LoadState:            viewmodel.LoadStateLoaded,
		CompatibilitySupport: viewmodel.SupportSupported, Tested: true,
	}
	detail := viewmodel.NodeDetailView{
		Summary: summary,
		Checks: []viewmodel.CheckView{
			{
				Kind: viewmodel.CheckKindFallback, Outcome: viewmodel.CheckOutcomeNotNeeded,
				At: &now, ExpectedStatus: 204,
				Failure: viewmodel.Reason{Code: viewmodel.ReasonPrimarySucceeded, Message: "primary succeeded"},
			},
			{
				Kind: viewmodel.CheckKindVPN, Outcome: viewmodel.CheckOutcomeFail,
				At: &now, ExpectedStatus: 204,
				Failure: viewmodel.Reason{Code: viewmodel.ReasonValidationFailed, Message: "expected HTTP 204, got timeout"},
			},
		},
	}
	for _, th := range theme.AllVariants() {
		deps := pages.Deps{Clock: fixtures.FixedClock{At: now}, Theme: th, Keys: keymap.Default()}
		m := New(deps).(*Model)
		m.SetSnapshot(viewmodel.Snapshot{CapturedAt: now})
		out := m.detailText(detail, 80)

		notNeeded := th.StatusStyle(theme.StatusMuted).Render("primary succeeded")
		if !strings.Contains(out, notNeeded) {
			t.Fatalf("%s: NOT_NEEDED reason did not use the neutral/muted style:\n%s", th.Profile, out)
		}
		dangerNotNeeded := th.StatusStyle(theme.StatusDanger).Render("primary succeeded")
		if !th.IsNoColor() && strings.Contains(out, dangerNotNeeded) {
			t.Fatalf("%s: NOT_NEEDED reason was styled as danger:\n%s", th.Profile, out)
		}

		dangerFail := th.StatusStyle(theme.StatusDanger).Render("expected HTTP 204, got timeout")
		if !strings.Contains(out, dangerFail) {
			t.Fatalf("%s: actual FAIL reason was not styled as danger:\n%s", th.Profile, out)
		}
		if th.IsNoColor() && strings.Contains(out, "\x1b[") {
			t.Fatalf("no-color detail emitted ANSI:\n%q", out)
		}
	}
}
