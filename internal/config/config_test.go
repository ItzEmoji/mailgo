package config

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, file string, env map[string]string, args ...string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(name string) string {
		if name == "MAILGO_CONFIG" {
			return path
		}
		return env[name]
	}
	return Load("serve", args, getenv, io.Discard)
}

func TestPrecedence(t *testing.T) {
	const file = `domain = "file.test"`
	env := map[string]string{"MAILGO_DOMAIN": "env.test"}
	tests := []struct {
		name, file string
		env        map[string]string
		args       []string
		want       string
	}{
		{"default", "", nil, nil, "test.local"},
		{"file overrides default", file, nil, nil, "file.test"},
		{"environment overrides file", file, env, nil, "env.test"},
		{"flag overrides environment", file, env, []string{"--domain", "flag.test"}, "flag.test"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(t, tt.file, tt.env, tt.args...)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Domain != tt.want {
				t.Errorf("Domain = %q, want %q", cfg.Domain, tt.want)
			}
		})
	}
}

func TestDefaultsAreLocalAndAuthenticated(t *testing.T) {
	cfg, err := load(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{cfg.SMTPAddr, cfg.IMAPAddr, cfg.HTTPAddr} {
		if !IsLoopback(addr) {
			t.Errorf("default address %s is not loopback", addr)
		}
	}
	if !cfg.SMTPAuth || cfg.AllowInsecureAuth {
		t.Errorf("SMTPAuth = %v, AllowInsecureAuth = %v", cfg.SMTPAuth, cfg.AllowInsecureAuth)
	}
	if cfg.MaxMessageSize != 25*1024*1024 || cfg.UnknownRecipients != Capture || cfg.DataDir == "" {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestFileTypes(t *testing.T) {
	cfg, err := load(t, "smtp_auth = false\nmax_message_size = 2048\npublic_smtp_port = 2525\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SMTPAuth || cfg.MaxMessageSize != 2048 || cfg.PublicSMTPPort != 2525 {
		t.Errorf("unexpected values: %+v", cfg)
	}
}

func TestInvalidSettingsNameTheSource(t *testing.T) {
	tests := []struct {
		name, file string
		env        map[string]string
		args       []string
		want       string
	}{
		{"unknown file key", `smpt_addr = "x"`, nil, nil, `unknown setting "smpt_addr"`},
		{"bad file value", `unknown_recipients = "drop"`, nil, nil, "unknown_recipients"},
		{"bad environment value", "", map[string]string{"MAILGO_SMTP_AUTH": "maybe"}, nil, "MAILGO_SMTP_AUTH"},
		{"bad flag value", "", nil, []string{"--http-addr", "8080"}, "http-addr"},
		{"size too large", "", nil, []string{"--max-message-size", "5GB"}, "max-message-size"},
		{"certificate without key", `tls_cert = "cert.pem"`, nil, nil, "tls_key"},
		{"extra argument", "", nil, []string{"extra"}, "extra"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := load(t, tt.file, tt.env, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestMissingExplicitFileIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.toml")
	_, err := Load("serve", []string{"--config", missing}, func(string) string { return "" }, io.Discard)
	if err == nil {
		t.Error("expected an error for a missing config file")
	}
}

func TestIsLoopback(t *testing.T) {
	tests := map[string]bool{
		"127.0.0.1:1025": true, "[::1]:1025": true, "localhost:1025": true,
		"0.0.0.0:1025": false, ":1025": false, "192.168.1.5:1025": false,
	}
	for addr, want := range tests {
		if got := IsLoopback(addr); got != want {
			t.Errorf("IsLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}
