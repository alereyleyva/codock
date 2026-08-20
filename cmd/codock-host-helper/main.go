package main

import (
	"os"

	"github.com/alereyleyva/codock/internal/hosthelper"
)

func main() {
	os.Exit(hosthelper.RunEnrollmentCommand(os.Args[1:], os.Stdout, os.Stderr))
}
