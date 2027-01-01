// Command mailgo is a mail server for local email testing.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/itzemoji/mailgo/internal/version"
)

const usage = `mailgo is a mail server for local email testing.

Usage:
  mailgo <command>

Commands:
  version    print version, commit and build date
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}
