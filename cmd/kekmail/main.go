// Command kekmail is the command-line client of KekMail (https://kekmail.com).
package main

import (
	"os"

	"github.com/KekMail/KekMail-CLI/internal/cli"
)

// version is set by the release build (-ldflags "-X main.version=1.2.3").
var version = ""

func main() {
	os.Exit(cli.Main(version, os.Args[1:]))
}
