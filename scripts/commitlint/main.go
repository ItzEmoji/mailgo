// Command commitlint checks that commit subjects follow Conventional Commits.
//
//	go run ./scripts/commitlint origin/main..HEAD
package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var subjectPattern = regexp.MustCompile(
	`^(feat|fix|docs|test|refactor|perf|build|ci|chore)(\([a-z0-9-]+\))?!?: [^A-Z\s].*[^.\s]$`)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: commitlint <revision range>")
		os.Exit(2)
	}
	out, err := exec.Command("git", "log", "--no-merges", "--format=%h %s", "--end-of-options", os.Args[1]).Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "commitlint: read git log:", err)
		os.Exit(1)
	}
	failed := false
	for line := range strings.Lines(string(out)) {
		hash, subject, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		if !validSubject(subject) {
			failed = true
			fmt.Fprintf(os.Stderr, "%s: %q is not a valid Conventional Commits subject\n", hash, subject)
		}
	}
	if failed {
		fmt.Fprintln(os.Stderr, "expected: type(scope): description, in lower case and without a final period")
		os.Exit(1)
	}
}

func validSubject(subject string) bool {
	return subjectPattern.MatchString(subject)
}
