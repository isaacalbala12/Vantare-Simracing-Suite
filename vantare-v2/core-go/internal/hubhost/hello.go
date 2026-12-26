package hubhost

import "vantare/core/internal/hubhost/module"

// ThemeBoot son los colores con los que Electron pinta antes de cargar.
type ThemeBoot struct {
	Palette string `json:"palette"`
	Scheme  string `json:"scheme"`
	Window  string `json:"window"`
	Sidebar string `json:"sidebar"`
	Text1   string `json:"text1"`
}

// WindowBoot es la ventana inicial.
type WindowBoot struct {
	Zoom      uint16 `json:"zoom"`
	Width     uint16 `json:"width"`
	Height    uint16 `json:"height"`
	Minimized bool   `json:"minimized"`
}

// Hello es el primer mensaje del anfitrión.
type Hello struct {
	Version  uint32     `json:"version"`
	Theme    ThemeBoot  `json:"theme"`
	Window   WindowBoot `json:"window"`
	Demo     bool       `json:"demo"`
	DemoName *string    `json:"demoName" strict:"required"`
}

// Boot es lo que los ajustes aportan al saludo.
type Boot struct {
	Palette, Scheme string
	Zoom            uint16
	Minimized       bool // "arrancar minimizado" guardado
}

// themes: bg-window, bg-sidebar y text-1 de hub-web/design/tokens.json
// (claro, oscuro). hello_test.go comprueba que no se separen.
var themes = map[string][2][3]string{
	"vantare":  {{"#edeaeb", "#e9e6e7", "#1a1010"}, {"#161314", "#1b1718", "#faf7f7"}},
	"classic":  {{"#f5f1f2", "#f7f3f4", "#1a1010"}, {"#12080b", "#0f0608", "#faf7f7"}},
	"deepseek": {{"#e9e9eb", "#f5f5f6", "#141417"}, {"#151517", "#0a0a0b", "#f8f8f9"}},
	"rose":     {{"#f5f1f4", "#f7f3f6", "#171417"}, {"#11090f", "#0d080c", "#f9f8f9"}},
	"grove":    {{"#f1f5f3", "#f3f7f5", "#141714"}, {"#09110d", "#080e0b", "#f8f9f8"}},
	"ocean":    {{"#f1f3f5", "#f3f5f7", "#141717"}, {"#080e12", "#060b0f", "#f8f9f9"}},
	"ember":    {{"#f5f2f1", "#f7f4f3", "#171414"}, {"#110c09", "#0e0907", "#f9f8f8"}},
	"iris":     {{"#f2f1f5", "#f4f3f7", "#141417"}, {"#0b0812", "#09070e", "#f8f8f9"}},
	"mono":     {{"#f3f3f3", "#f5f5f5", "#151515"}, {"#0d0d0d", "#0b0b0b", "#f9f9f9"}},
}

// NewHello monta el saludo. "Arrancar minimizado" vale cuando Windows arranca el
// Hub (background), no cuando lo abre el usuario; un lanzador antiguo que no dice
// ninguna de las dos respeta el ajuste.
func NewHello(boot Boot, interactive, background bool) (Hello, error) {
	variants, ok := themes[boot.Palette]
	if !ok {
		return Hello{}, errFrame
	}
	colors := variants[1] // "system" pinta oscuro
	if boot.Scheme == "light" {
		colors = variants[0]
	}
	return Hello{
		Version: module.Version,
		Theme:   ThemeBoot{boot.Palette, boot.Scheme, colors[0], colors[1], colors[2]},
		Window:  WindowBoot{Zoom: boot.Zoom, Width: 1440, Height: 900, Minimized: boot.Minimized && (!interactive || background)},
	}, nil
}
