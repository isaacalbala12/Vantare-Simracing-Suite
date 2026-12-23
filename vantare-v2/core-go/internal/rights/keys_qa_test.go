//go:build qa_license

package rights

import "testing"

func TestQABuildAcceptsQAKeys(t *testing.T) {
	if _, err := PublicKeys("qa-a1b2c3d4:11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"); err != nil {
		t.Fatal(err)
	}
}
