package main

import "testing"

func TestValidSubject(t *testing.T) {
	tests := map[string]bool{
		"feat(smtp): accept authenticated messages": true,
		"fix: keep UIDs stable after expunge":       true,
		"feat(store)!: change the message schema":   true,
		"chore(main): release 1.0.0":                true,
		"Add a feature":                             false,
		"feat(smtp): Accept messages":               false,
		"feat(smtp): accept messages.":              false,
		"feature(smtp): accept messages":            false,
		"feat(smtp):accept messages":                false,
	}
	for subject, want := range tests {
		if got := validSubject(subject); got != want {
			t.Errorf("validSubject(%q) = %v, want %v", subject, got, want)
		}
	}
}
