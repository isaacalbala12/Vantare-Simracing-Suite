package flows

import (
	"io"
	"log"
	"os"
	"strings"

	"vantare/core/internal/domain"
)

// Junto a cada grabación va una nota con el juego del que salió: la base no lo
// guarda. Las anteriores no la tienen y no se supone ninguno. Va aparte de la
// de [RecordingInfoSuffix], que se compara entera, y sin colgar del nombre de
// la base: lo que empieza por él se toma por una grabación sin cerrar.

// RecordingGameSuffix sustituye a ".duckdb" en el nombre de la base.
const RecordingGameSuffix = ".game"

// RecordingGamePath es la nota de una base.
func RecordingGamePath(database string) string {
	return strings.TrimSuffix(database, ".duckdb") + RecordingGameSuffix
}

// NoteRecordingGame anota el juego; uno desconocido no se anota.
func NoteRecordingGame(database, game string) {
	if domain.KnownSimulator(game) == domain.UnknownSimulator {
		return
	}
	if err := os.WriteFile(RecordingGamePath(database), []byte(game), 0o666); err != nil {
		log.Printf("anotar juego de la grabación: %v", err)
	}
}

// ReadRecordingGame devuelve "lmu", "acc" o "" si no se sabe.
func ReadRecordingGame(database string) string {
	file, err := os.Open(RecordingGamePath(database))
	if err != nil {
		return ""
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, 16))
	if err != nil || domain.KnownSimulator(string(content)) == domain.UnknownSimulator {
		return ""
	}
	return string(content)
}
