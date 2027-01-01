// Package config loads the mailgo settings. Command-line flags override
// environment variables, which override the config file, which overrides the
// defaults.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

const envPrefix = "MAILGO_"

// UnknownRecipients says what happens to mail for an address without a mailbox.
type UnknownRecipients string

const (
	// Capture stores the message in the catch-all store.
	Capture UnknownRecipients = "capture"
	// Reject refuses the recipient with a permanent SMTP error.
	Reject UnknownRecipients = "reject"
)

// Config holds all settings.
type Config struct {
	SMTPAddr          string
	IMAPAddr          string
	HTTPAddr          string
	DataDir           string
	Domain            string
	SMTPAuth          bool
	UnknownRecipients UnknownRecipients
	MaxMessageSize    int64
	TLSCert           string
	TLSKey            string
	AllowInsecureAuth bool
	LogLevel          slog.Level
	PublicHost        string
	PublicSMTPPort    int
	PublicIMAPPort    int
}

// setting connects one option to its name in the config file. The environment
// variable and flag names are derived from it.
type setting struct {
	name  string
	usage string
	set   func(*Config, string) error
}

func (s setting) env() string  { return envPrefix + strings.ToUpper(s.name) }
func (s setting) flag() string { return strings.ReplaceAll(s.name, "_", "-") }

var settings = []setting{
	{"smtp_addr", "SMTP listen `address`", func(c *Config, v string) error { return setAddr(&c.SMTPAddr, v) }},
	{"imap_addr", "IMAP listen `address`", func(c *Config, v string) error { return setAddr(&c.IMAPAddr, v) }},
	{"http_addr", "web UI listen `address`", func(c *Config, v string) error { return setAddr(&c.HTTPAddr, v) }},
	{"data_dir", "`directory` for the database", func(c *Config, v string) error { return setNonEmpty(&c.DataDir, v) }},
	{"domain", "default mail `domain` for new mailboxes", func(c *Config, v string) error { return setNonEmpty(&c.Domain, v) }},
	{"smtp_auth", "require SMTP authentication (`true or false`)", func(c *Config, v string) error { return setBool(&c.SMTPAuth, v) }},
	{"unknown_recipients", "`capture or reject` mail for unknown addresses", func(c *Config, v string) error {
		switch u := UnknownRecipients(v); u {
		case Capture, Reject:
			c.UnknownRecipients = u
			return nil
		}
		return fmt.Errorf("%q is not valid, use \"capture\" or \"reject\"", v)
	}},
	{"max_message_size", "maximum message `size`, for example 25MB", func(c *Config, v string) error { return setSize(&c.MaxMessageSize, v) }},
	{"tls_cert", "TLS certificate `file` (PEM)", func(c *Config, v string) error { c.TLSCert = v; return nil }},
	{"tls_key", "TLS private key `file` (PEM)", func(c *Config, v string) error { c.TLSKey = v; return nil }},
	{"allow_insecure_auth", "allow login without TLS on non-loopback addresses (`true or false`)", func(c *Config, v string) error { return setBool(&c.AllowInsecureAuth, v) }},
	{"log_level", "log `level`: debug, info, warn or error", func(c *Config, v string) error { return c.LogLevel.UnmarshalText([]byte(v)) }},
	{"public_host", "`host` name shown in the connection settings", func(c *Config, v string) error { return setNonEmpty(&c.PublicHost, v) }},
	{"public_smtp_port", "SMTP `port` shown in the connection settings", func(c *Config, v string) error { return setPort(&c.PublicSMTPPort, v) }},
	{"public_imap_port", "IMAP `port` shown in the connection settings", func(c *Config, v string) error { return setPort(&c.PublicIMAPPort, v) }},
}

func defaults() *Config {
	return &Config{
		SMTPAddr:          "127.0.0.1:1025",
		IMAPAddr:          "127.0.0.1:1143",
		HTTPAddr:          "127.0.0.1:8080",
		Domain:            "test.local",
		SMTPAuth:          true,
		UnknownRecipients: Capture,
		MaxMessageSize:    25 << 20,
		LogLevel:          slog.LevelInfo,
		PublicHost:        "localhost",
		PublicSMTPPort:    1025,
		PublicIMAPPort:    1143,
	}
}

// Load reads the settings for the named command. It writes flag help to output
// and returns flag.ErrHelp when help was requested.
func Load(command string, args []string, getenv func(string) string, output io.Writer) (*Config, error) {
	flags := flag.NewFlagSet("mailgo "+command, flag.ContinueOnError)
	flags.SetOutput(output)
	configFile := flags.String("config", "", "config `file` (TOML)")
	flagValues := map[string]string{}
	for _, s := range settings {
		flags.Func(s.flag(), s.usage, func(v string) error {
			flagValues[s.name] = v
			return s.set(defaults(), v) // report a bad value together with the flag name
		})
	}
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}

	cfg := defaults()
	path := *configFile
	if path == "" {
		path = getenv(envPrefix + "CONFIG")
	}
	if err := cfg.applyFile(path); err != nil {
		return nil, err
	}
	for _, s := range settings {
		if v := getenv(s.env()); v != "" {
			if err := s.set(cfg, v); err != nil {
				return nil, fmt.Errorf("environment variable %s: %w", s.env(), err)
			}
		}
		if v, ok := flagValues[s.name]; ok {
			if err := s.set(cfg, v); err != nil {
				return nil, fmt.Errorf("flag --%s: %w", s.flag(), err)
			}
		}
	}
	return cfg, cfg.finish()
}

// applyFile reads the config file. An empty path means the default location,
// where a missing file is fine.
func (c *Config) applyFile(path string) error {
	optional := path == ""
	if optional {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil // no home directory, for example in a container
		}
		path = filepath.Join(dir, "mailgo", "config.toml")
	}
	values := map[string]any{}
	if _, err := toml.DecodeFile(path, &values); err != nil {
		if optional && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("config file %s: %w", path, err)
	}
	for _, s := range settings {
		v, ok := values[s.name]
		if !ok {
			continue
		}
		delete(values, s.name)
		if err := s.set(c, fmt.Sprint(v)); err != nil {
			return fmt.Errorf("config file %s: %s: %w", path, s.name, err)
		}
	}
	for name := range values {
		return fmt.Errorf("config file %s: unknown setting %q", path, name)
	}
	return nil
}

func (c *Config) finish() error {
	if c.DataDir == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("find a data directory (set data_dir to choose one): %w", err)
		}
		c.DataDir = filepath.Join(dir, "mailgo")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return errors.New("tls_cert and tls_key must be set together")
	}
	return nil
}

// IsLoopback reports whether a listen address accepts local connections only.
func IsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func setNonEmpty(dst *string, v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("must not be empty")
	}
	*dst = v
	return nil
}

func setAddr(dst *string, v string) error {
	_, port, err := net.SplitHostPort(v)
	if err != nil {
		return fmt.Errorf("%q is not a listen address, use host:port", v)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("%q has no valid port", v)
	}
	*dst = v
	return nil
}

func setBool(dst *bool, v string) error {
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fmt.Errorf("%q is not valid, use true or false", v)
	}
	*dst = b
	return nil
}

func setPort(dst *int, v string) error {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q is not a port between 1 and 65535", v)
	}
	*dst = n
	return nil
}

// setSize accepts plain bytes or a number followed by KB, MB or GB, which are
// powers of 1024. The IMAP append limit is a 32-bit value, so sizes stop there.
func setSize(dst *int64, v string) error {
	number, factor := strings.ToUpper(strings.TrimSpace(v)), int64(1)
	for suffix, f := range map[string]int64{"KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30} {
		if rest, ok := strings.CutSuffix(number, suffix); ok {
			number, factor = strings.TrimSpace(rest), f
			break
		}
	}
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil || n < 1 || n > math.MaxUint32/factor {
		return fmt.Errorf("%q is not a valid size below 4GB, use for example 25MB", v)
	}
	*dst = n * factor
	return nil
}
