package main

import (
	"os"

	"github.com/mouriya-s-lab/meerkat/packages/acprpc/fakeacp"
)

func main() {
	os.Exit(fakeacp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
