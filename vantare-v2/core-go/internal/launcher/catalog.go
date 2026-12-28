// Package launcher es el motor del Launcher que comparten el Hub y el residente:
// catálogo, documento, discovery local, cadenas, procesos propios y disparadores.
package launcher

// CatalogApp es una aplicación oficial.
type CatalogApp struct {
	ID, Name, Category string
	Executables        []string
	Matchers           []string
	Paths              []string
	SteamID            uint32
}

// Catalog conserva los IDs, ejecutables y AppID de Steam de siempre.
var Catalog = []CatalogApp{
	{ID: "lmu", Name: "Le Mans Ultimate", Category: "Simulador", Executables: []string{"Le Mans Ultimate.exe", "LMU.exe"}, Matchers: []string{"le mans ultimate"}, SteamID: 2_399_420},
	{ID: "acc", Name: "Assetto Corsa Competizione", Category: "Simulador", Executables: []string{"AC2-Win64-Shipping.exe"}, Matchers: []string{"assetto corsa competizione"}, SteamID: 805_550},
	{ID: "obs", Name: "OBS Studio", Category: "Streaming", Executables: []string{"obs64.exe", "obs32.exe"}, Matchers: []string{"obs studio"}, Paths: []string{`%PROGRAMFILES%\obs-studio\bin\64bit`, `%PROGRAMFILES(X86)%\obs-studio\bin\64bit`}},
	{ID: "crewchief", Name: "CrewChief", Category: "Utilidad", Executables: []string{"CrewChiefV4.exe", "CrewChief.exe"}, Matchers: []string{"crewchief", "crew chief"}, Paths: []string{`%LOCALAPPDATA%\CrewChief`}},
	{ID: "discord", Name: "Discord", Category: "Utilidad", Executables: []string{"Discord.exe", "Update.exe"}, Matchers: []string{"discord"}, Paths: []string{`%LOCALAPPDATA%\Discord`, `%PROGRAMFILES%\Discord`}},
	{ID: "spotify", Name: "Spotify", Category: "Audio", Executables: []string{"Spotify.exe"}, Matchers: []string{"spotify"}, Paths: []string{`%APPDATA%\Spotify`, `%LOCALAPPDATA%\Spotify`}},
	{ID: "motec", Name: "MoTeC", Category: "Telemetría", Executables: []string{"app.exe", "i2.exe", "MoTeC.exe"}, Matchers: []string{"motec"}, Paths: []string{`%PROGRAMFILES%\MoTeC`, `%PROGRAMFILES(X86)%\MoTeC`}},
	{ID: "simhub", Name: "SimHub", Category: "Telemetría", Executables: []string{"SimHubWPF.exe", "SimHub.exe"}, Matchers: []string{"simhub"}, Paths: []string{`%PROGRAMFILES%\SimHub`, `%PROGRAMFILES(X86)%\SimHub`, `%LOCALAPPDATA%\SimHub`}},
}

// IsGame: el ensayo de un perfil no abre juegos.
func IsGame(id string) bool { return id == "lmu" || id == "acc" }

func catalogApp(id string) *CatalogApp {
	for i := range Catalog {
		if Catalog[i].ID == id {
			return &Catalog[i]
		}
	}
	return nil
}
