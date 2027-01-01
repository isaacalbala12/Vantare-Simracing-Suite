package lmu

import "testing"

// Lo que manda LMU en nuestras capturas, con el reloj en marcha y en verde:
// sectores «UNKNOWN», que no son ni amarilla ni verde, y el estado en texto.
func TestSessionFlagsAsText(t *testing.T) {
	info, err := decodeSession([]byte(`{"gamePhase":5,"sectorFlag":["UNKNOWN","UNKNOWN","UNKNOWN"],"session":"PRACTICE1","yellowFlagState":"NONE"}`))
	if err != nil || info.globalYellow || len(info.flags) != 0 || info.unknownYellow != "" {
		t.Fatal(info, err)
	}
	// Un texto que no conocemos no se adivina.
	info, err = decodeSession([]byte(`{"yellowFlagState":"SOMETHING"}`))
	if err != nil || info.globalYellow || info.unknownYellow != "SOMETHING" {
		t.Fatal(info, err)
	}
	info, err = decodeSession([]byte(`{"yellowFlagState":2}`))
	if err != nil || !info.globalYellow || info.unknownYellow != "" {
		t.Fatal(info, err)
	}
}
