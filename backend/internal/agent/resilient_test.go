package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type failingInvestigator struct{}

func (failingInvestigator) Investigate(context.Context, string, string) (string, error) {
	return "", errors.New("bedrock unavailable")
}

func TestResilientInvestigatorUsesConservativeFallback(t *testing.T) {
	result, err := NewResilientInvestigator(failingInvestigator{}).Investigate(context.Background(), "system", "alarm evidence")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Bedrock 诊断服务当前不可用", "alarm evidence", "**回滚判断**：不建议"} {
		if !strings.Contains(result, expected) {
			t.Fatalf("fallback result missing %q: %s", expected, result)
		}
	}
}
