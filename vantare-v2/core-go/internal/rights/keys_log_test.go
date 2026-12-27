//go:build !qa_license

package rights

import (
	"io"
	"os"
	"testing"
)

func TestRejectedQARegistryLogsOnceWithoutKeyDetails(t *testing.T) {
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	original := os.Stderr
	os.Stderr = write
	_, rejected := PublicKeys("qa-a1b2c3d4:11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo")
	os.Stderr = original
	write.Close()
	logged, err := io.ReadAll(read)
	if err != nil || rejected == nil || string(logged) != "clave QA ignorada en build sin qa-license\n" {
		t.Fatalf("%v %v %q", rejected, err, logged)
	}
}
