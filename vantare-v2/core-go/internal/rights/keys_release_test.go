//go:build !qa_license

package rights

import (
	"testing"

	"vantare/core/internal/services"
)

// A final binary is built without qa_license: no registry naming a test key
// loads, whatever else it contains, so nothing signed by it can ever verify.
func TestFinalBuildRejectsQAKeys(t *testing.T) {
	const key = "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"
	if _, err := PublicKeys("production:" + key); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"qa-a1b2c3d4", "QA-a1b2c3d4", "Qa-a1b2c3d4"} {
		if v, err := PublicKeys("production:" + key + "," + id + ":" + key); v != nil || err != services.ErrUnconfigured {
			t.Errorf("%s accepted: %v", id, err)
		}
	}
}
