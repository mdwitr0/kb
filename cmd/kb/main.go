package main

import (
	"context"
	"os"
)

func main() {
	code := RunWithStdin(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	os.Exit(code)
}
