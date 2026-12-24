package ipc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Casos de native/ipc/tests/launcher_review.rs y launcher_review_blocked_set.rs.

const (
	lookalikeNotice = "\nAtención: letras o signos que imitan a los normales, marcados así: [U+…].\n"
	// Palabras en ruso: propias, «АСС» y «ехе» que imitan, y un nombre.
	games = "\u0418\u0433\u0440\u044b"
	acc   = "\u0410\u0421\u0421"
	exe   = "\u0435\u0445\u0435"
	ivan  = "\u0418\u0432\u0430\u043d"
	skype = "\u0405\u03ba\u0443\u0440\u0435"
)

var (
	// Puntos y barras que imitan: bloquean en cualquier parte de la ruta.
	signs = []rune("\u2024\uff0e\ufe52\ua4f8\u0701\u0702\u0660\u06f0\u2215\u2044\u29f5\u29f8\u29f9\u2216\uff0f\uff3c\ufe68\u2571\u2572")
	// Puntos que solo explican un bloqueo.
	dots = []rune("\u00b7\u0387\u2027\u22c5\uff61\u3002\u30fb")

	blockedLookalike = ReviewBlocked{BlockedReasonLookalike}
	blockedUnusual   = ReviewBlocked{BlockedReasonUnusualPath}
)

type reviewExample struct {
	Input map[string]any `json:"input"`
	Pages []string       `json:"pages"`
}

func reviewExamples(t *testing.T) map[string]reviewExample {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(rustNative, "ipc", "tests", "launcher_review_opus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var examples map[string]reviewExample
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&examples); err != nil {
		t.Fatal(err)
	}
	return examples
}

// short es el perfil «corto», una copia nueva cada vez.
func short(t *testing.T) map[string]any { return reviewExamples(t)["corto"].Input }

func stepOf(input map[string]any, i int) map[string]any {
	return input["steps"].([]any)[i].(map[string]any)
}

// message no escapa U+2028 y compañía de forma distinta a la prueba de Rust:
// para la revisión solo cuenta el texto decodificado.
func message(t *testing.T, input any) string {
	t.Helper()
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(input); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func shownPages(t *testing.T, input any) string {
	t.Helper()
	pages, err := ReviewPages(message(t, input))
	if err != nil {
		t.Fatalf("la revisión se construye: %v", err)
	}
	return strings.Join(pages, "\n")
}

func withPath(t *testing.T, path string) map[string]any {
	input := short(t)
	stepOf(input, 0)["path"] = path
	return input
}

func wantError(t *testing.T, input any, want error, label string) {
	t.Helper()
	if _, err := ReviewPages(message(t, input)); err != want {
		t.Errorf("%q: %#v, se esperaba %#v", label, err, want)
	}
}

func assertBlocked(t *testing.T, path string, want ReviewBlocked) {
	t.Helper()
	wantError(t, withPath(t, path), want, path)
}

func assertClean(t *testing.T, path string) {
	t.Helper()
	pages, err := ReviewPages(message(t, withPath(t, path)))
	if err != nil || !CanTrust(pages) {
		t.Errorf("%q no debe bloquear: %v", path, err)
		return
	}
	all := strings.Join(pages, "\n")
	if !strings.Contains(all, "Programa: "+path) || strings.Contains(all, "[U+") || strings.Contains(all, lookalikeNotice) {
		t.Errorf("%q no debe marcarse: %s", path, all)
	}
}

func assertMarked(t *testing.T, path, mark string) {
	t.Helper()
	pages := shownPages(t, withPath(t, path))
	if !strings.Contains(pages, mark) || !strings.Contains(pages, lookalikeNotice) || strings.Contains(pages, path) {
		t.Errorf("%q: falta %q en %s", path, mark, pages)
	}
}

func TestReviewExamplesMatchRust(t *testing.T) {
	examples := reviewExamples(t)
	for name, count := range map[string]int{"corto": 1, "largo": 2, "argumentos": 2, "invisibles": 1, "sin-pasos": 1} {
		pages, err := ReviewPages(message(t, examples[name].Input))
		if err != nil || len(pages) != count || !slices.Equal(pages, examples[name].Pages) {
			t.Errorf("%s: %v %q", name, err, pages)
		}
		if CanTrust(pages) != (name != "sin-pasos") {
			t.Errorf("%s: confianza", name)
		}
	}
}

func TestReviewRefusesToTruncate(t *testing.T) {
	for _, n := range []int{201, 1056} {
		input := short(t)
		stepOf(input, 0)["args"] = []string{"-EncodedCommand", strings.Repeat("a", n)}
		wantError(t, input, ErrReviewTooLong, "argumento")
	}
	wantError(t, withPath(t, strings.Repeat("x", 261)), ErrReviewTooLong, "ruta")
	input := short(t)
	input["steps"] = slices.Repeat([]any{stepOf(input, 0)}, 100)
	wantError(t, input, ErrReviewTooLong, "pasos")
}

func TestReviewFramingAndDeadline(t *testing.T) {
	if bytes.Equal(FramePages([]string{"ab", "c"}), FramePages([]string{"a", "bc"})) {
		t.Error("las páginas no quedan separadas")
	}
	want := "\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x02ab"
	if string(FramePages([]string{"ab"})) != want {
		t.Error("trama")
	}
	if !AuthorizationCurrent(1000, 11000) || AuthorizationCurrent(1000, 11001) || AuthorizationCurrent(1000, 999) {
		t.Error("plazo")
	}
}

func TestReviewDisclosesInvisibles(t *testing.T) {
	for _, r := range [][2]rune{{0xa0, 0xa0}, {0x2000, 0x200a}, {0x202f, 0x202f}, {0x205f, 0x205f}, {0x3000, 0x3000},
		{0x2800, 0x2800}, {0x3164, 0x3164}, {0x115f, 0x1160}, {0xffa0, 0xffa0}, {0x34f, 0x34f},
		{0xfe00, 0xfe0f}, {0x180b, 0x180d}, {0xe0000, 0xe007f}, {0xfff9, 0xfffb}} {
		for c := r[0]; c <= r[1]; c++ {
			input := short(t)
			stepOf(input, 0)["args"] = []string{"x" + string(c) + "y"}
			pages := shownPages(t, input)
			if !strings.Contains(pages, "Atención:") || !strings.Contains(pages, fmt.Sprintf("x[U+%04X]y", c)) || strings.ContainsRune(pages, c) {
				t.Errorf("U+%04X no se ve", c)
			}
		}
	}
}

func TestReviewMarksEveryField(t *testing.T) {
	for _, c := range []struct{ field, value, mark string }{
		{"name", "Creador de C\u043entenido", "Creador de C[U+043E]ntenido"},
		{"hotkey", "Ctrl + \u0410lt + L", "Ctrl + [U+0410]lt + L"},
		{"app", "St\u0435am", "St[U+0435]am"},
		{"path", "C:\\Games\\g\u03bfme\\game.exe", "g[U+03BF]me"},
		{"args", "-\u0430pplaunch", "-[U+0430]pplaunch"},
		{"args", "--profile=g\u043e\u043ed", "--profile=g[U+043E][U+043E]d"},
		{"args", "\u2212applaunch", "[U+2212]applaunch"},
	} {
		input := short(t)
		switch c.field {
		case "name", "hotkey":
			input[c.field] = c.value
		case "app", "path":
			stepOf(input, 0)[c.field] = c.value
		default:
			stepOf(input, 1)["args"] = []string{"--minimize-to-tray", c.value}
		}
		pages := shownPages(t, input)
		if !strings.Contains(pages, c.mark) || !strings.Contains(pages, lookalikeNotice) || strings.Contains(pages, c.value) {
			t.Errorf("%s: %s", c.field, pages)
		}
	}
	if utf8.RuneCountInString(strings.Trim(lookalikeNotice, "\n")) > reviewWrap {
		t.Error("el aviso no cabe en una línea")
	}
}

func TestReviewMarksLookalikes(t *testing.T) {
	skypeMarked := "[U+0405][U+03BA][U+0443][U+0440][U+0435]"
	for _, c := range [][2]string{
		// Mezcla con latín dentro de una palabra.
		{"C:\\Program Files (x86)\\St\u0435am\\steam.exe", "St[U+0435]am\\steam.exe"},
		{"C:\\Program Files\\obs-studi\u043e\\bin\\obs64.exe", "obs-studi[U+043E]\\bin"},
		{"C:\\Games\\\u0405team\\x.exe", "\\[U+0405]team\\"},
		{"C:\\Users\\isaac\\Sp\u03bftify\\Spotify.exe", "Sp[U+03BF]tify\\"},
		{"C:\\Games\\\u039aart.exe", "[U+039A]art.exe"},
		{"C:\\Games\\Spot\u0131fy.exe", "Spot[U+0131]fy.exe"},
		{"C:\\Games\\\uff53\uff54\uff45\uff41\uff4d\\x.exe", "[U+FF53][U+FF54][U+FF45][U+FF41][U+FF4D]\\"},
		{"C:\\Games\\\U0001d69cteam.exe", "[U+1D69C]team.exe"},
		{"C:\\Games\\st\u0435\u200dam.exe", "st[U+0435][U+200D]am.exe"},
		{"C:\\Games\\obs\uff16\uff14.exe", "obs[U+FF16][U+FF14].exe"},
		{"C:\\Games\\\u03bcTorrent.exe", "[U+03BC]Torrent.exe"},
		// Letras de riesgo fuera de la lista de pares.
		{"C:\\Games\\St\u03b5am.exe", "St[U+03B5]am.exe"},
		{"C:\\Games\\Ope\u043f.exe", "Ope[U+043F].exe"},
		{"C:\\Games\\Sp\u1f40tify.exe", "Sp[U+1F40]tify.exe"},
		{"C:\\Games\\\u0570ello.exe", "[U+0570]ello.exe"},
		{"C:\\Games\\\u13aapp.exe", "[U+13AA]pp.exe"},
		{"C:\\Games\\\ua4e2team.exe", "[U+A4E2]team.exe"},
		{"C:\\Games\\Lo\u0261itech.exe", "Lo[U+0261]itech.exe"},
		{"C:\\Games\\\u212aeyboard.exe", "[U+212A]eyboard.exe"},
		{"C:\\Games\\\u216cogitech.exe", "[U+216C]ogitech.exe"},
		{"C:\\Games\\\u01c0auncher.exe", "[U+01C0]auncher.exe"},
		{"C:\\Games\\St\u1d07am.exe", "St[U+1D07]am.exe"},
		// Signos que imitan a los ASCII y no bloquean.
		{"C:\\Games\\obs\u2010studio\\x.exe", "obs[U+2010]studio\\"},
		{"C:\\Games\\obs\u2011studio\\x.exe", "obs[U+2011]studio\\"},
		// Formas precompuestas y descompuestas.
		{"C:\\Games\\M\u04e7torsport.exe", "M[U+04E7]torsport.exe"},
		{"C:\\Games\\M\u043e\u0308torsport.exe", "M[U+043E][U+0308]torsport.exe"},
		{"C:\\Games\\Sp\u03cctify.exe", "Sp[U+03CC]tify.exe"},
		{"C:\\Users\\" + ivan + "\\St\u0301\u0435\u0301am.exe", "St\u0301[U+0435][U+0301]am.exe"},
		// Palabra solo de letras de la lista en una ruta latina.
		{"C:\\Program Files (x86)\\Microsoft\\" + skype + "\\run.exe", skypeMarked},
		{"C:\\Steam\\steamapps\\common\\" + acc + "\\acc.exe", "common\\[U+0410][U+0421][U+0421]\\"},
		{"C:\\Users\\Public\\\u041e\u0412\u0405\\obs64.exe", "Public\\[U+041E][U+0412][U+0405]\\"},
		{"C:\\Games\\Game_\u0410\u0420\u0420\\run.exe", "Game_[U+0410][U+0420][U+0420]\\"},
		// Dos alfabetos en una palabra, aunque haya letras propias.
		{"C:\\Users\\" + ivan + "\\" + skype + "\\a.exe", skypeMarked},
		// Nombres que se ven idénticos a latinos.
		{"C:\\\u0421\u0421\u0421\u0420.exe", "[U+0421][U+0421][U+0421][U+0420].exe"},
		{"C:\\\u0415\u0445\u043e.exe", "[U+0415][U+0445][U+043E].exe"},
		{"C:\\\u039f\u03a7\u0399.bat", "[U+039F][U+03A7][U+0399].bat"},
		// Lisu, cherokee, armenio y otras que nunca son «propias».
		{"C:\\Program Files (x86)\\\ua4e2\ua4d4\ua4f0\ua4ee\ua4df\\steam.exe", "[U+A4E2][U+A4D4][U+A4F0][U+A4EE][U+A4DF]"},
		{"C:\\Program Files (x86)\\\u13da\u13a2\u13ac\u13aa\u13b7\\steam.exe", "[U+13DA][U+13A2][U+13AC][U+13AA][U+13B7]"},
		{"C:\\Games\\\ua4e2\ua4d4\ua4f0\ua4ee\ua4df.exe", "[U+A4E2][U+A4D4][U+A4F0][U+A4EE][U+A4DF].exe"},
		{"C:\\Games\\\u0585\u057d\\x.exe", "[U+0585][U+057D]\\x.exe"},
		{"C:\\Games\\" + acc + " \u04c0\\\u0430\u0441\u0441.exe", "[U+0410][U+0421][U+0421] [U+04C0]\\[U+0430][U+0441][U+0441].exe"},
		{"C:\\Games\\\u04c0" + acc + "\\x.exe", "[U+04C0][U+0410][U+0421][U+0421]"},
		{"C:\\Games\\\ua646" + acc + "\\x.exe", "[U+A646][U+0410][U+0421][U+0421]"},
		{"C:\\Games\\\u037fava\\x.exe", "[U+037F]ava"},
		{"C:\\Games\\St\uff45am\u30fc\\steam.exe", "St[U+FF45]am\u30fc"},
		// Una letra propia de otro alfabeto no apaga la regla.
		{"C:\\Steam\\common\\" + acc + "\u30fc2024\\acc.exe", "[U+0410][U+0421][U+0421]"},
		{"C:\\Games\\" + acc + " \u4e00 2024\\acc.exe", "[U+0410][U+0421][U+0421]"},
	} {
		assertMarked(t, c[0], c[1])
	}
}

func TestReviewLeavesOwnAlphabetsAlone(t *testing.T) {
	for _, path := range []string{
		"C:\\" + games + "\\\u0445\u043e\u0440.exe",
		"C:\\Users\\\u041e\u043b\u0435\u0433\\\u0441\u043e\u043a.bat",
		"C:\\" + games + "\\\u043a\u0430\u043a.exe",
		"C:\\" + games + "\\\u0432\u0441\u0435.exe",
		"C:\\Users\\" + ivan + "\\\u0421\u0421\u0421\u0420.exe",
		"C:\\\u0422\u0435\u0441\u0442 \u0438\u0433\u0440\u044b\\\u043e\u043d\u0430.exe",
		"C:\\Users\\\u0421\u0435\u0440\u0433\u0435\u0439\\\u0420\u041e\u0421\u0421\u0418\u042f.bat",
		"C:\\Users\\" + ivan + "\\\u041a\u0430\u0441\u043f\u0435\u0440\u0441\u043a\u0438\u0439\\avp.exe",
		"C:\\\u041a\u0438\u0457\u0432\\\u0406\u0433\u0440\u0438\\\u0433\u0440\u0430.exe",
		"C:\\\u0407\u0436\u0430\u043a.bat",
		"C:\\\u0418\u0433\u0440\u0438\\\u0421\u044a\u0441\u0442\u0435\u0437\u0430\u043d\u0438\u0435.exe",
		"C:\\\u03a0\u03b1\u03b9\u03c7\u03bd\u03af\u03b4\u03b9.exe",
		"C:\\\u0391\u03b3\u03ce\u03bd\u03b1\u03c2\\a.exe",
		"C:\\\u0418\u0433\u0440\u0430\\game.exe",
		"C:\\\u0418\u0433\u0440\u0430_v2.exe",
		"C:\\\u0418\u0433\u0440\u0430-2024.bat",
		"C:\\" + games + "\\\u0438\u0433\u0440\u044b.\u0440\u0444\\run.exe",
		"C:\\" + games + "\\\u043d\u0430\u0441\u0442\u0440\u043e\u0439\u043a\u0438.\u043a\u043e\u043d\u0444\\run.exe",
		"C:\\" + games + "\\\u0421\u0435\u0437\u043e\u043d 1.\u042d\u0442\u0430\u043f 2\\run.exe",
		"C:\\\u30b2\u30fc\u30e0\\ver1.\u30b2\u30fc\u30e0\\run.exe",
		"C:\\Users\\Jos\u00e9\\caf\u00e9.v2\\x.exe",
		"C:\\Users\\Jos\u00e9\\caf\u00e9.caf\u00e9\\x.exe",
		"C:\\Users\\Jose\u0301\\Fa\u00e7ade.exe",
		"C:\\\u00d1and\u00fa\\M\u00f6torsport.exe",
		"C:\\Users\\I\u015f\u0131k\\a.exe",
		"C:\\\u30b2\u30fc\u30e0\\\u30ec\u30fc\u30b9.exe",
		"C:\\PC\u30b2\u30fc\u30e0\\run.exe",
		"C:\\\u00b5Torrent\\a.exe",
		"C:\\\uff30\uff23\u30b2\u30fc\u30e0\\x.exe",
		"C:\\\u7b2c\uff12\u7ae0\\x.exe",
		"C:\\\u0418\u0433\u0440\u0430\uff12\\x.exe",
		"C:\\Games\\F1 \u2153\\x.exe",
		"C:/" + games + "/x.\u0435\u0445/ru.exe",
		"C:\\" + games + "\\x.\u0435\u0445\\ru.exe",
	} {
		assertClean(t, path)
	}
	input := short(t)
	stepOf(input, 0)["args"] = []string{"--\u0438\u043c\u044f=\u0445\u043e\u0440"}
	input["name"] = games + " \u0445\u043e\u0440"
	// Un punto fuera de la ruta no es una extensión.
	stepOf(input, 0)["app"] = games + ".\u0440\u0430\u0441"
	if pages := shownPages(t, input); strings.Contains(pages, "[U+") || strings.Contains(pages, lookalikeNotice) {
		t.Errorf("no debe marcarse: %s", pages)
	}
}

// blockedCases es el corpus cerrado de #2579 con el motivo de cada ruta.
func blockedCases() map[string]ReviewBlocked {
	out := map[string]ReviewBlocked{}
	add := func(reason ReviewBlocked, paths ...string) {
		for _, p := range paths {
			out[p] = reason
		}
	}
	inGames := func(reason ReviewBlocked, names ...string) {
		for _, n := range names {
			add(reason, "C:\\Games\\"+n, "C:/"+games+"/"+n)
		}
	}
	// Extensiones que no son ASCII, con y sin letras que imiten.
	inGames(blockedLookalike,
		"steam.\ua4f0\ua4eb\ua4f0", "steam.\u13ac\u13a0\u13ac", "steam.\u0585\u057d", "steam.\uff45\uff58\uff45", "steam.\u0435xe",
		"steam."+exe+"\u200b\u200b\u200b", "steam."+exe+"\ufe0f\ufe0f\ufe0f", "steam."+exe+"\u0301\u0301\u0301",
		"steam."+exe+" \u200b", "steam."+exe+" .\u200b", "steam."+exe+"\u3000", "steam."+exe+"\u00a0", "steam."+exe+" .")
	inGames(blockedUnusual, "steam.exe\u200b", "steam.ex e", "game.caf\u00e9", "\u0438\u0433\u0440\u044b.\u0440\u0444", "app.appref-ms")
	add(blockedLookalike, "C:\\Games\\."+exe)
	add(blockedUnusual, "C:/"+games+"/."+exe)
	// Sin punto ASCII no hay extensión.
	for _, dot := range dots {
		d := string(dot)
		add(blockedLookalike, "C:\\Program Files (x86)\\Steam\\steam"+d+"exe", "C:\\Games\\steam"+d+"exe",
			"C:\\Games\\steam.exe"+d, "C:\\Games\\a"+d+"b\\app.appref-ms", "C:\\Games\\steam"+d+"exe\\")
	}
	// U+0323 es un acento: NFD y NFC dan el mismo motivo.
	add(blockedUnusual, "C:\\Program Files (x86)\\Steam\\steam\u0323exe", "C:\\Games\\a\u0323.appref-ms", "C:\\Games\\\u1ea1.appref-ms")
	add(blockedUnusual, "C:\\Games\\steam", "C:\\Games\\"+games, "C:\\Games\\my."+exe+"\\steam",
		"C:\\"+games+"\\steam."+exe+"\\", "C:\\"+games+"\\steam."+exe+"\\.\\", "C:\\Games\\steam.exe\\",
		"C:\\Games\\steam.", "C:", "C:\\", "D:x", "\\\\server\\share", "\\\\server\\share\\")
	for _, sign := range signs {
		add(blockedLookalike, "C:\\Games\\steam"+string(sign)+"exe", "C:\\Games"+string(sign)+"steam.exe")
	}
	add(blockedLookalike,
		"C:\\Program Files (x86)\\Steam\\steam."+exe, "C:\\Users\\"+ivan+"\\steam."+exe,
		"C:\\Games\\steam.\u0415\u0425\u0415", "C:\\Games\\steam.e\u0445e", "C:\\Games\\steam.\uff45\uff58\uff45",
		"C:\\Games\\steam.\u04e7xe", "C:\\Games\u2215steam", "C:\\\u2024\\steam.exe", "C:\\Games\\"+acc,
		"C:\\"+games+"\\steam."+exe+" ", "C:\\"+games+"\\steam."+exe+".", "C:\\"+games+"\\steam."+exe+"::$DATA",
		"C:\\Games\\steam."+exe+" ")
	add(blockedUnusual,
		"C:\\\u0420rogram\\app.appref-ms", "C:\\Games\\"+acc+"\\steam", "C:\\Games\\obs\u2010studio",
		"C:\\"+games+"\\"+games,
		"C:\\Games\\\u043d\u0430\u0441\u0442\u0440\u043e\u0439\u043a\u0438.\u043a\u043e\u043d\u0444",
		"C:\\Games\\\u0421\u0435\u0437\u043e\u043d 1.\u042d\u0442\u0430\u043f 2",
		// Windows recorta el final y «:» abre otro flujo.
		"C:\\Games\\steam.exe ", "C:\\Games\\steam.exe.", "C:\\Games\\steam.exe\u00a0", "C:\\Games\\steam\u00a0",
		"C:\\Games\\steam\u3000", "C:\\Games\\steam.exe:stream", "\\\\?\\C:\\Games\\steam.exe::$DATA")
	return out
}

func TestReviewBlockedSet(t *testing.T) {
	for path, reason := range blockedCases() {
		assertBlocked(t, path, reason)
	}
	// Un disfraz en otro paso que no sea el primero, también.
	for _, sign := range signs {
		input := short(t)
		stepOf(input, 2)["path"] = "C:\\Games\\steam" + string(sign) + "exe"
		wantError(t, input, blockedLookalike, "paso 3")
	}
	paths := []string{
		"C:\\" + games + "\\game.exe", "C:\\Games\\caf\u00e9.v2\\x.exe", "C:\\\uff30\uff23\u30b2\u30fc\u30e0\\a.exe",
		"C:\\Games\\my." + exe + "\\x.exe", "C:\\Games\\my." + exe + "\\x.y.exe", "C:/Games/my.folder/x.tar.gz",
		"C:\\Games\\.exe", "C:\\\u30b2\u30fc\u30e0\\\u30b2\u30fc\u30e0\u30fb\u30e9\u30f3\u30c1\u30e3\u30fc.exe",
		"C:\\Games\\steam.exe", "C:/Games/steam.exe", "\\\\?\\C:\\Games\\steam.exe", "//?/C:/Games/steam.exe",
		"\\\\.\\D:\\Games\\steam.exe", "D:steam.exe", "Games\\steam.exe", "\\\\server\\share\\steam.exe",
		"C:\\M\u00fasica\\Col\u00b7lecci\u00f3\\instal\u00b7lador.exe", "C:\\\u6e38\u620f\u3002\\\u6e38\u620f.exe",
	}
	// Se pueden marcar, pero no bloquear.
	for _, path := range paths {
		if pages, err := ReviewPages(message(t, withPath(t, path))); err != nil || !CanTrust(pages) {
			t.Errorf("%q no debe bloquear: %v", path, err)
		}
	}
	// Un punto medio en un programa normal tampoco marca.
	normal := []string{
		"C:\\\u30b2\u30fc\u30e0\\\u30b2\u30fc\u30e0\u30fb\u30e9\u30f3\u30c1\u30e3\u30fc.exe",
		"C:\\M\u00fasica\\Col\u00b7lecci\u00f3\\instal\u00b7lador.exe", "C:\\\u6e38\u620f\u3002\\\u6e38\u620f.exe",
	}
	for _, dot := range dots {
		normal = append(normal, "C:\\Games\\a"+string(dot)+"b.exe", "C:\\Games"+string(dot)+"\\steam.exe")
	}
	for _, path := range normal {
		assertClean(t, path)
	}
	// Una ruta vacía es «no disponible», no «bloqueada».
	wantError(t, withPath(t, ""), ErrReviewUnavailable, "vacía")
}

// Cada carácter de los bloques con puntos, letras que imitan e invisibles, en
// cuatro sitios de la ruta.
func TestReviewOneCharacterRules(t *testing.T) {
	for _, r := range [][2]rune{{0, 0x33ff}, {0xa000, 0xabff}, {0xfe00, 0xffff}, {0x1d400, 0x1d7ff}, {0xe0000, 0xe007f}} {
		for c := r[0]; c <= r[1]; c++ {
			if !utf8.ValidRune(c) {
				continue
			}
			sign := slices.Contains(signs, c) || c == ':'
			alnum := asciiLetter(c) || c >= '0' && c <= '9'
			for _, test := range []struct {
				path    string
				blocked bool
			}{
				{"C:\\Games\\steam" + string(c) + "exe", c != '.'},
				{"C:\\Games" + string(c) + "x\\steam.exe", sign},
				{"C:\\Games\\a" + string(c) + "b.exe", sign},
				{"C:\\Games\\steam.exe" + string(c), !alnum},
			} {
				if got := blockedPath(test.path) != 0; got != test.blocked {
					t.Fatalf("%q: bloqueada=%v", test.path, got)
				}
			}
		}
	}
}

func TestReviewBlockedWins(t *testing.T) {
	const unusual = "C:\\Games\\app.appref-ms"
	const lookalike = "C:\\Games\\steam\u2024exe"
	both := map[string]ReviewBlocked{unusual: blockedUnusual, lookalike: blockedLookalike}
	// Decide el primero de los bloqueados, haya lo que haya delante.
	for first, later := range map[string]string{unusual: lookalike, lookalike: unusual} {
		input := withPath(t, first)
		stepOf(input, 2)["path"] = later
		wantError(t, input, both[first], first)
		stepOf(input, 0)["path"], stepOf(input, 1)["path"] = "", first
		wantError(t, input, both[first], first)
	}
	for _, c := range []struct {
		field string
		value any
		alone error
	}{
		{"path", "", ErrReviewUnavailable},
		{"path", "C:\\" + strings.Repeat("a", 254) + ".exe", ErrReviewTooLong},
		{"args", []string{strings.Repeat("a", 201)}, ErrReviewTooLong},
	} {
		input := short(t)
		stepOf(input, 0)[c.field] = c.value
		wantError(t, input, c.alone, c.field)
		for _, later := range []int{1, 2} {
			for path, reason := range both {
				input := short(t)
				stepOf(input, 0)[c.field] = c.value
				stepOf(input, later)["path"] = path
				wantError(t, input, reason, c.field+path)
			}
		}
	}
	for path, reason := range both {
		input := withPath(t, path)
		stepOf(input, 0)["args"] = []string{strings.Repeat("a", 201)}
		wantError(t, input, reason, path)
	}
	input := short(t)
	steps := slices.Repeat([]any{stepOf(input, 0)}, 100)
	input["steps"] = steps
	wantError(t, input, ErrReviewTooLong, "cien pasos")
	input["steps"] = append(steps, withPath(t, lookalike)["steps"].([]any)[0])
	wantError(t, input, blockedLookalike, "ciento uno")
	// Más de 260 caracteres no se juzga.
	padded := func(n int) string {
		tail := "\\steam\u2024exe"
		return "C:\\" + strings.Repeat("a", n-3-utf8.RuneCountInString(tail)) + tail
	}
	assertBlocked(t, padded(260), blockedLookalike)
	input = withPath(t, padded(261))
	wantError(t, input, ErrReviewTooLong, "261")
	stepOf(input, 1)["path"] = unusual
	wantError(t, input, blockedUnusual, "261 y otro")
}

func TestReviewMessageSize(t *testing.T) {
	const review = 64 << 10
	messageOf := func(path string, size int) string {
		input := withPath(t, path)
		input["name"] = ""
		input["name"] = strings.Repeat("a", size-len(message(t, input)))
		out := message(t, input)
		if len(out) != size {
			t.Fatalf("tamaño %d", len(out))
		}
		return out
	}
	check := func(text string, want error) {
		t.Helper()
		if _, err := ReviewPages(text); err != want {
			t.Errorf("%d bytes: %#v, se esperaba %#v", len(text), err, want)
		}
	}
	clean := "C:\\Games\\steam.exe"
	check(messageOf(clean, review), nil)
	for _, n := range []int{review + 1, MaxStatusBytes, MaxStatusBytes + 1} {
		check(messageOf(clean, n), ErrReviewTooLong)
	}
	for path, reason := range map[string]ReviewBlocked{"C:\\Games\\app.appref-ms": blockedUnusual, "C:\\Games\\steam\u2024exe": blockedLookalike} {
		for _, n := range []int{review, review + 1, MaxStatusBytes} {
			check(messageOf(path, n), reason)
		}
		check(messageOf(path, MaxStatusBytes+1), ErrReviewTooLong)
	}
	// Sin perfil no hay rutas que juzgar.
	broken := messageOf("C:\\Games\\steam\u2024exe", review+2)
	check(broken[:len(broken)-1], ErrReviewTooLong)
}

func TestReviewUnreadableMessages(t *testing.T) {
	good := message(t, short(t))
	for name, text := range map[string]string{
		"vacío":            "",
		"basura":           "{",
		"cola":             good + "x",
		"campo de más":     strings.Replace(good, "{", `{"extra":1,`, 1),
		"campo repetido":   strings.Replace(good, "{", `{"name":"a",`, 1),
		"sin nombre":       strings.Replace(good, `"name":`, `"nombre":`, 1),
		"argumento nulo":   strings.Replace(good, `"2399420"`, `null`, 1),
		"pasos nulos":      `{"name":"a","startup":false,"hotkey":"","firstDelay":0,"retries":0,"steps":null}`,
		"reintentos 256":   strings.Replace(good, `"retries":0`, `"retries":256`, 1),
		"sustituto suelto": strings.Replace(good, "Spotify", `\ud800`, 1),
		"utf-8 roto":       strings.Replace(good, "Spotify", "\xff", 1),
	} {
		if pages, err := ReviewPages(text); !errors.Is(err, ErrReviewUnavailable) {
			t.Errorf("%s: %v %q", name, err, pages)
		}
	}
	input := withPath(t, "C:\\Games\\steam\u2024exe")
	stepOf(input, 0)["path"] = nil
	stepOf(input, 1)["path"] = "C:\\Games\\steam\u2024exe"
	wantError(t, input, ErrReviewUnavailable, "ruta nula")
}

func TestReviewAlreadyRunning(t *testing.T) {
	for policy, notice := range map[string]string{
		"restart": "   Si ya está abierta: la reinicia si la abrió Vantare",
		"reuse":   "   Si ya está abierta: la usa",
		"ask":     "   Si ya está abierta: te pregunta",
	} {
		input := short(t)
		input["alreadyRunning"] = policy
		var got []string
		for _, line := range strings.Split(shownPages(t, input), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "Si ya está abierta") {
				got = append(got, line)
			}
		}
		if !slices.Equal(got, []string{notice, notice, notice}) {
			t.Errorf("%s: %q", policy, got)
		}
	}
	input := short(t)
	legacy := shownPages(t, input)
	input["alreadyRunning"] = nil
	if strings.Contains(legacy, "Si ya está abierta") || shownPages(t, input) != legacy {
		t.Error("un mensaje anterior no lleva aviso")
	}
	for _, unknown := range []any{"future", map[string]any{}} {
		input := short(t)
		input["alreadyRunning"] = unknown
		wantError(t, input, ErrReviewUnavailable, "política futura")
		stepOf(input, 0)["path"] = "C:/QA/programa"
		wantError(t, input, blockedUnusual, "política futura y ruta")
	}
}

func TestReviewNoticeCountsInBudget(t *testing.T) {
	step := map[string]any{"app": "QA", "path": "C:/QA/app.exe", "args": []string{}, "steam": false, "delay": 0}
	steps := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = map[string]any{"app": "QA", "path": step["path"], "args": []string{}, "steam": false, "delay": 0}
		}
		return out
	}
	profile := map[string]any{"name": "QA", "startup": false, "hotkey": "", "firstDelay": 0, "retries": 0,
		"alreadyRunning": "restart", "steps": steps(12)}
	pages, err := ReviewPages(message(t, profile))
	if err != nil || len(pages) != 3 {
		t.Fatalf("%d %v", len(pages), err)
	}
	for i, want := range []int{23, 23, 26} {
		if got := pageLines(pages[i]); got != want {
			t.Errorf("página %d: %d líneas", i, got)
		}
	}
	// Una línea más rebasa la última página.
	profile["steps"].([]any)[11].(map[string]any)["path"] = "C:/QA/" + strings.Repeat("a", 61) + ".exe"
	wantError(t, profile, ErrReviewTooLong, "línea de más")
	profile["steps"] = steps(13)
	wantError(t, profile, ErrReviewTooLong, "trece con aviso")
	delete(profile, "alreadyRunning")
	if pages, err := ReviewPages(message(t, profile)); err != nil || len(pages) != 3 {
		t.Errorf("trece sin aviso: %d %v", len(pages), err)
	}
	profile["alreadyRunning"] = "restart"
	profile["steps"] = steps(128)
	wantError(t, profile, ErrReviewTooLong, "128")
}

func TestReviewMarkConsequences(t *testing.T) {
	// Fuera de la ruta del programa un signo solo marca.
	input := short(t)
	stepOf(input, 0)["args"] = []string{"--log=a\u2024txt"}
	stepOf(input, 0)["app"] = "Steam\uff0fBig"
	if pages := shownPages(t, input); !strings.Contains(pages, "--log=a[U+2024]txt") || !strings.Contains(pages, "Steam[U+FF0F]Big") || !strings.Contains(pages, lookalikeNotice) {
		t.Error(pages)
	}
	for _, c := range []struct {
		path      string
		lookalike bool
	}{
		{"C:\\M\u04e7tor.exe", true}, {"C:\\M\u043e\u0308tor.exe", true},
		{"C:\\M\u00f6tor.exe", false}, {"C:\\Mo\u0308tor.exe", false},
		{"C:\\Games\\\u0401\u0425\u041e\\x.exe", true}, {"C:\\Games\\\u0415\u0308\u0425\u041e\\x.exe", true},
		{"C:\\" + ivan + "\\\u0401\u0425\u041e\\x.exe", false}, {"C:\\" + ivan + "\\\u0415\u0308\u0425\u041e\\x.exe", false},
	} {
		if strings.Contains(shownPages(t, withPath(t, c.path)), lookalikeNotice) != c.lookalike {
			t.Errorf("%q", c.path)
		}
	}
	input = short(t)
	input["name"] = strings.Repeat("a", 57) + "\u0435bc"
	if pages := shownPages(t, input); !strings.Contains(pages, "«"+strings.Repeat("a", 57)+"…»") || strings.Contains(pages, "[U+04") || !strings.Contains(pages, lookalikeNotice) {
		t.Errorf("etiqueta cortada: %s", pages)
	}
	input = short(t)
	stepOf(input, 0)["app"] = "St\u0435am\u200b"
	if pages := shownPages(t, input); !strings.Contains(pages, "caracteres invisibles") || !strings.Contains(pages, lookalikeNotice) || !strings.Contains(pages, "St[U+0435]am[U+200B]") {
		t.Error(pages)
	}
	// Un disfraz nunca hereda la huella del perfil limpio; una palabra propia sale tal cual.
	clean, _ := ReviewPages(message(t, short(t)))
	forged, err := ReviewPages(message(t, withPath(t, "C:\\Program Files (x86)\\St\u0435am\\steam.exe")))
	if err != nil || !CanTrust(forged) || bytes.Equal(FramePages(clean), FramePages(forged)) {
		t.Error("huella heredada")
	}
	own, err := ReviewPages(message(t, withPath(t, "C:\\Program Files (x86)\\\u0418\u0433\u0440\u0430\\steam.exe")))
	if err != nil || strings.Replace(own[0], "\u0418\u0433\u0440\u0430", "Steam", 1) != clean[0] {
		t.Errorf("%v %q", err, own)
	}
	// Las marcas cuentan en el presupuesto de la página.
	input = short(t)
	stepOf(input, 0)["args"] = []string{"x" + strings.Repeat("o", 199)}
	shownPages(t, input)
	stepOf(input, 0)["args"] = []string{"x" + strings.Repeat("\u043e", 199)}
	wantError(t, input, ErrReviewTooLong, "marcas")
}

func TestReviewHostileText(t *testing.T) {
	for _, name := range []string{
		strings.Repeat("\u0301", 20000), "x" + strings.Repeat("\u043e\u0308", 10000), strings.Repeat(".", 30000),
		"a." + strings.Repeat("\u0435", 20000), strings.Repeat("\U0010ffff\ue000\ufffd\U0001d400\uff21.\u0301", 3000),
		strings.Repeat("\\=/,;\" \u3000\u2028\u2024", 5000),
	} {
		input := short(t)
		input["name"] = name
		text := message(t, input)
		if _, err := ReviewPages(text); len(text) <= 64<<10 && err != nil {
			t.Errorf("%d bytes: %v", len(text), err)
		}
	}
	for _, path := range []string{strings.Repeat(".", 250), strings.Repeat("\\.", 125), "a." + strings.Repeat("\u0301", 250)} {
		_, err := ReviewPages(message(t, withPath(t, path)))
		var blocked ReviewBlocked
		if err != nil && err != ErrReviewTooLong && !errors.As(err, &blocked) {
			t.Error(err)
		}
	}
}
