package config

import (
	"bytes"
	"io"
	"os"
	"reflect"
	"testing"
)

const exampleFile = "../../mailgo.example.toml"

func TestExampleFileMatchesTheDefaults(t *testing.T) {
	noEnv := func(string) string { return "" }
	got, err := Load("serve", []string{"--config", exampleFile, "--data-dir", "data"}, noEnv, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := defaults()
	want.DataDir = "data"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("example file = %+v, want the defaults %+v", got, want)
	}
}

func TestEverySettingIsDocumented(t *testing.T) {
	for _, file := range []string{exampleFile, "../../README.md"} {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range settings {
			if !bytes.Contains(content, []byte(s.name)) {
				t.Errorf("%s does not mention %s", file, s.name)
			}
		}
	}
}
