package main

import (
	"os"

	"github.com/mouriya-s-lab/meerkat/packages/omprpc/fakeomp"
)

func main() {
	os.Exit(fakeomp.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
