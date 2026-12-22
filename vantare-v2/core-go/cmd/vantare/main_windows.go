package main

import (
	"os"

	"vantare/core/internal/supervisor"
)

var (
	version = "0.0.0"
	channel = "development"
)

func main() {
	app := supervisor.Wiring{Version: version, Channel: channel}
	os.Exit(app.Execute(os.Args[1:]))
}
