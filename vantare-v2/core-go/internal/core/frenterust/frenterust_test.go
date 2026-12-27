package frenterust

import (
	"archive/tar"
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"path"
	"strings"
	"testing"
)

// La regla del cronómetro da hueco porque las grabaciones congeladas no traen
// mLapStartET. Si una nueva lo trae, hay que calcularlo de verdad.
func TestFrozenRecordingsHaveNoLapStart(t *testing.T) {
	const testdata = "../../../../testdata/"
	check := func(name string, frame []byte) int {
		n := int(binary.LittleEndian.Uint32(frame[1736:]))
		for i := range n {
			if v := binary.LittleEndian.Uint64(frame[2192+i*584+256:]); v != 0 {
				t.Fatalf("%s, coche %d: mLapStartET %x", name, i, v)
			}
		}
		return n
	}
	cars := 0
	for _, name := range []string{"lmu-fixture.bin", "lmu-menu-fixture.bin", "lmu-1.4-menu-fixture.bin", "lmu-1.4.1.3-menu-fixture.bin", "lmu-1.4.2.0-menu-fixture.bin"} {
		frame, err := os.ReadFile(testdata + name)
		if err != nil {
			t.Fatal(err)
		}
		cars += check(name, frame)
	}
	file, err := os.Open(testdata + "rust-port/lmu47-high-rate-60s.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzip, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(unzip); ; {
		h, err := r.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(path.Base(h.Name), "shm-") {
			frame, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			cars += check(h.Name, frame)
		}
	}
	if cars < 3600*47 {
		t.Fatalf("solo %d coches revisados", cars)
	}
}
