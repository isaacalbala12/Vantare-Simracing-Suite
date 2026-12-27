package hubhost

import (
	"strings"
	"testing"
)

func TestTheUIGetsAClosedEnvironmentAndAnExactCredential(t *testing.T) {
	t.Setenv("VANTARE_BOOT_TOKEN", "secret")
	t.Setenv("PATH", "p")
	env := strings.Join(uiEnvironment("tmp", "name", "token", "data"), "\n")
	if strings.Contains(env, "VANTARE_BOOT_TOKEN") || !strings.Contains(env, "PATH=p") ||
		!strings.Contains(env, "VANTARE_HUB_PIPE=name") || !strings.Contains(env, "TEMP=tmp") {
		t.Fatal(env)
	}
	token := strings.Repeat("a", 64)
	if !authenticated([]byte(`{"kind":"authenticate","token":"`+token+`"}`), token) {
		t.Fatal("exact")
	}
	for _, message := range []string{
		`{"kind":"authenticate","token":"` + token[1:] + `"}`,
		`{"kind":"authenticate","token":"` + strings.Repeat("b", 64) + `"}`,
		`{"kind":"ready","token":"` + token + `"}`,
		`{"kind":"authenticate","token":"` + token + `","x":1}`,
		`{"kind":"authenticate"}`,
	} {
		if authenticated([]byte(message), token) {
			t.Error(message)
		}
	}
}
