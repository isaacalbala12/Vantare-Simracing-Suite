package app

import "fmt"

// VersionLine es la respuesta a --version de todos los ejecutables.
func VersionLine(version, channel string) string {
	if channel == "" {
		channel = "development"
	}
	return fmt.Sprintf("Vantare Native %s (%s)", version, channel)
}
