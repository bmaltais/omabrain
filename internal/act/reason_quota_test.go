package act

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bmaltais/omabrain/internal/brain"
)

func TestReasonOfASpentQuotaIsTheCLIsText(t *testing.T) {
	err := &brain.DownError{Brain: "copilot", Reason: fmt.Errorf("%w: You have exceeded your monthly quota (Request ID: x)", brain.ErrQuota).Error()}
	if got := reason(err); !strings.HasPrefix(got, "You have exceeded your monthly quota") {
		t.Errorf("reason = %q", got)
	}
}
