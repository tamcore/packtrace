package main

import (
	"os"

	"github.com/tamcore/packtrace/internal/cmd"
)

func main() { os.Exit(cmd.Run(os.Args[1:])) }
