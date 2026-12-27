package launcherresident

import (
	"strings"
	"testing"
)

func TestInstanceAndAccountAre64LowerHex(t *testing.T) {
	for _, bad := range []string{"", strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if _, err := parseInstance(bad); err == nil {
			t.Error(bad)
		}
		if _, err := parseAccount(bad); err == nil {
			t.Error(bad)
		}
	}
	if _, err := parseInstance(strings.Repeat("0f", 32)); err != nil {
		t.Fatal(err)
	}
}
