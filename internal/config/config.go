// Package config reads server settings from a config file, environment
// variables, and CLI flag overrides.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"code.reedpeople.com/tehgreedo/submarine-server/internal/mail"
)

// DefaultConfigPath is checked automatically when no --config flag is given.
const DefaultConfigPath = "/etc/submarine-server/submarine.conf"

// Signup modes.
const (
	SignupOpen      = "open"      // anyone may sign up
	SignupAllowlist = "allowlist" // only emails added with `allow add`
	SignupClosed    = "closed"    // accounts come only from `user create`
)

type Config struct {
	ListenAddr string // LISTEN_ADDR / --listen
	DBPath     string // DB_PATH / --db
	BasePath   string // BASE_PATH / --base-path, e.g. "/submarine"; empty serves at the root
	Signup     string // SIGNUP / --signup

	// TrustProxyHeader names the header carrying the real client IP
	// (e.g. CF-Connecting-IP). Leave empty unless the port is reachable
	// only through that proxy, since clients can forge it otherwise.
	TrustProxyHeader string

	MaxBodyBytes int64 // MAX_BODY_MB / --max-body-mb
	MaxBlobChars int   // MAX_RECORD_MB / --max-record-mb, stored as hex characters

	ServerName string // SERVER_NAME / --server-name, used in email subjects
	SMTP       mail.SMTPConfig

	// Admin web UI, on its own listener. Disabled when AdminAddr is empty.
	AdminAddr        string // ADMIN_ADDR / --admin-addr
	AdminPassword    string // ADMIN_PASSWORD / --admin-password: HTTP basic auth
	AccessTeamDomain string // CF_ACCESS_TEAM_DOMAIN / --cf-access-team-domain
	AccessAUD        string // CF_ACCESS_AUD / --cf-access-aud
	AdminNoAuth      bool   // ADMIN_INSECURE_NO_AUTH / --admin-insecure-no-auth

	// TLS / HTTPS. Mandatory when ListenAddr or AdminAddr is non-loopback
	// unless AllowInsecureHTTP is true.
	TLSCert           string   // TLS_CERT / --tls-cert
	TLSKey            string   // TLS_KEY / --tls-key
	TLSSelfSigned     bool     // TLS_SELF_SIGNED / --tls-self-signed
	TLSSANs           []string // TLS_SANS / --tls-sans
	AllowInsecureHTTP bool     // ALLOW_INSECURE_HTTP / --insecure-http
}

// Overrides holds optional CLI flag values. Nil pointers mean "unset".
type Overrides struct {
	ListenAddr        *string
	Port              *int
	DBPath            *string
	BasePath          *string
	Signup            *string
	TrustProxyHeader  *string
	MaxBodyMB         *int
	MaxRecordMB       *int
	ServerName        *string
	SMTPHost          *string
	SMTPPort          *string
	SMTPSecurity      *string
	SMTPUsername      *string
	SMTPPassword      *string
	SMTPFrom          *string
	AdminAddr         *string
	AdminPassword     *string
	AccessTeamDomain  *string
	AccessAUD         *string
	AdminNoAuth       *bool
	TLSCert           *string
	TLSKey            *string
	TLSSelfSigned     *bool
	TLSSANs           *string
	AllowInsecureHTTP *bool
}

func (c Config) AccessEnabled() bool { return c.AccessTeamDomain != "" }

func (c Config) SMTPEnabled() bool { return c.SMTP.Host != "" }

func (c Config) TLSEnabled() bool {
	return (c.TLSCert != "" && c.TLSKey != "") || c.TLSSelfSigned
}

// IsLoopbackAddr reports whether addr binds strictly to a loopback host
// (127.0.0.0/8, ::1, or localhost). Empty or wildcard hosts (:8080, 0.0.0.0, ::)
// return false.
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// FromEnv loads configuration from the default config file (if present) and
// environment variables.
func FromEnv() (Config, error) {
	return Load("", Overrides{})
}

// Load reads configuration with precedence:
// CLI overrides > environment variables > config file > built-in defaults.
// If configPath is non-empty, the file must exist and be readable; if empty,
// DefaultConfigPath is loaded if it exists.
func Load(configPath string, ov Overrides) (Config, error) {
	fileVals := map[string]string{}
	if configPath != "" {
		var err error
		fileVals, err = parseFile(configPath)
		if err != nil {
			return Config{}, fmt.Errorf("read config %q: %w", configPath, err)
		}
	} else if autoPath := findAutoConfig(); autoPath != "" {
		var err error
		fileVals, err = parseFile(autoPath)
		if err != nil {
			return Config{}, fmt.Errorf("read config %q: %w", autoPath, err)
		}
	}

	get := func(key, def string) string {
		if v, ok := os.LookupEnv(key); ok && v != "" {
			return v
		}
		if v, ok := fileVals[key]; ok && v != "" {
			return v
		}
		return def
	}
	getBool := func(key string) bool {
		return strings.EqualFold(get(key, ""), "true")
	}
	getInt := func(key string, def int) (int, error) {
		v := get(key, "")
		if v == "" {
			return def, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("%s must be a positive integer (got %q)", key, v)
		}
		return n, nil
	}

	c := Config{
		ListenAddr:       get("LISTEN_ADDR", ":8080"),
		DBPath:           get("DB_PATH", "data/submarine.db"),
		BasePath:         get("BASE_PATH", ""),
		Signup:           strings.ToLower(get("SIGNUP", SignupAllowlist)),
		TrustProxyHeader: get("TRUST_PROXY_HEADER", ""),
		ServerName:       get("SERVER_NAME", "Submarine Sync"),
		SMTP: mail.SMTPConfig{
			Host:     get("SMTP_HOST", ""),
			Port:     get("SMTP_PORT", "587"),
			Username: get("SMTP_USERNAME", ""),
			Password: get("SMTP_PASSWORD", ""),
			From:     get("SMTP_FROM", ""),
			Security: strings.ToLower(get("SMTP_SECURITY", "starttls")),
		},
		AdminAddr:         get("ADMIN_ADDR", ""),
		AdminPassword:     get("ADMIN_PASSWORD", ""),
		AccessTeamDomain:  get("CF_ACCESS_TEAM_DOMAIN", ""),
		AccessAUD:         get("CF_ACCESS_AUD", ""),
		AdminNoAuth:       getBool("ADMIN_INSECURE_NO_AUTH"),
		TLSCert:           get("TLS_CERT", ""),
		TLSKey:            get("TLS_KEY", ""),
		TLSSelfSigned:     getBool("TLS_SELF_SIGNED"),
		TLSSANs:           splitCSV(get("TLS_SANS", "")),
		AllowInsecureHTTP: getBool("ALLOW_INSECURE_HTTP"),
	}
	bodyMB, err := getInt("MAX_BODY_MB", 20)
	if err != nil {
		return c, err
	}
	recordMB, err := getInt("MAX_RECORD_MB", 4)
	if err != nil {
		return c, err
	}

	// Apply CLI flag overrides.
	if ov.ListenAddr != nil {
		c.ListenAddr = *ov.ListenAddr
	}
	if ov.Port != nil {
		if *ov.Port < 1 || *ov.Port > 65535 {
			return c, fmt.Errorf("port must be between 1 and 65535 (got %d)", *ov.Port)
		}
		portStr := strconv.Itoa(*ov.Port)
		if host, _, err := net.SplitHostPort(c.ListenAddr); err == nil && host != "" {
			c.ListenAddr = net.JoinHostPort(host, portStr)
		} else {
			c.ListenAddr = ":" + portStr
		}
	}
	if ov.DBPath != nil {
		c.DBPath = *ov.DBPath
	}
	if ov.BasePath != nil {
		c.BasePath = *ov.BasePath
	}
	if ov.Signup != nil {
		c.Signup = strings.ToLower(*ov.Signup)
	}
	if ov.TrustProxyHeader != nil {
		c.TrustProxyHeader = *ov.TrustProxyHeader
	}
	if ov.MaxBodyMB != nil {
		if *ov.MaxBodyMB <= 0 {
			return c, fmt.Errorf("max-body-mb must be a positive integer (got %d)", *ov.MaxBodyMB)
		}
		bodyMB = *ov.MaxBodyMB
	}
	if ov.MaxRecordMB != nil {
		if *ov.MaxRecordMB <= 0 {
			return c, fmt.Errorf("max-record-mb must be a positive integer (got %d)", *ov.MaxRecordMB)
		}
		recordMB = *ov.MaxRecordMB
	}
	if ov.ServerName != nil {
		c.ServerName = *ov.ServerName
	}
	if ov.SMTPHost != nil {
		c.SMTP.Host = *ov.SMTPHost
	}
	if ov.SMTPPort != nil {
		c.SMTP.Port = *ov.SMTPPort
	}
	if ov.SMTPSecurity != nil {
		c.SMTP.Security = strings.ToLower(*ov.SMTPSecurity)
	}
	if ov.SMTPUsername != nil {
		c.SMTP.Username = *ov.SMTPUsername
	}
	if ov.SMTPPassword != nil {
		c.SMTP.Password = *ov.SMTPPassword
	}
	if ov.SMTPFrom != nil {
		c.SMTP.From = *ov.SMTPFrom
	}
	if ov.AdminAddr != nil {
		c.AdminAddr = *ov.AdminAddr
	}
	if ov.AdminPassword != nil {
		c.AdminPassword = *ov.AdminPassword
	}
	if ov.AccessTeamDomain != nil {
		c.AccessTeamDomain = *ov.AccessTeamDomain
	}
	if ov.AccessAUD != nil {
		c.AccessAUD = *ov.AccessAUD
	}
	if ov.AdminNoAuth != nil {
		c.AdminNoAuth = *ov.AdminNoAuth
	}
	if ov.TLSCert != nil {
		c.TLSCert = *ov.TLSCert
	}
	if ov.TLSKey != nil {
		c.TLSKey = *ov.TLSKey
	}
	if ov.TLSSelfSigned != nil {
		c.TLSSelfSigned = *ov.TLSSelfSigned
	}
	if ov.TLSSANs != nil {
		c.TLSSANs = splitCSV(*ov.TLSSANs)
	}
	if ov.AllowInsecureHTTP != nil {
		c.AllowInsecureHTTP = *ov.AllowInsecureHTTP
	}

	c.BasePath = strings.TrimRight(c.BasePath, "/")
	c.AccessTeamDomain = normalizeTeamDomain(c.AccessTeamDomain)
	c.MaxBodyBytes = int64(bodyMB) << 20
	c.MaxBlobChars = recordMB << 21 // hex: two characters per byte

	switch c.Signup {
	case SignupOpen, SignupAllowlist, SignupClosed:
	default:
		return c, fmt.Errorf("SIGNUP must be open, allowlist or closed (got %q)", c.Signup)
	}
	if c.BasePath != "" && !strings.HasPrefix(c.BasePath, "/") {
		return c, fmt.Errorf("BASE_PATH must start with / (got %q)", c.BasePath)
	}
	if c.SMTPEnabled() {
		switch c.SMTP.Security {
		case "starttls", "tls", "none":
		default:
			return c, fmt.Errorf("SMTP_SECURITY must be starttls, tls or none (got %q)", c.SMTP.Security)
		}
		if c.SMTP.From == "" {
			return c, fmt.Errorf("SMTP_FROM is required when SMTP_HOST is set")
		}
	}
	if (c.AccessTeamDomain == "") != (c.AccessAUD == "") {
		return c, fmt.Errorf("CF_ACCESS_TEAM_DOMAIN and CF_ACCESS_AUD must be set together")
	}
	if c.AdminAddr != "" && !c.AccessEnabled() && c.AdminPassword == "" && !c.AdminNoAuth {
		return c, fmt.Errorf("ADMIN_ADDR is set but the admin UI has no authentication: set " +
			"CF_ACCESS_TEAM_DOMAIN + CF_ACCESS_AUD (recommended) and/or ADMIN_PASSWORD, " +
			"or ADMIN_INSECURE_NO_AUTH=true if the port is unreachable to anyone else")
	}

	if (c.TLSCert == "") != (c.TLSKey == "") {
		return c, fmt.Errorf("TLS_CERT and TLS_KEY must be set together")
	}
	if c.TLSCert != "" && c.TLSSelfSigned {
		return c, fmt.Errorf("cannot set both TLS_CERT/TLS_KEY and TLS_SELF_SIGNED")
	}
	if !c.TLSEnabled() && !c.AllowInsecureHTTP {
		if !IsLoopbackAddr(c.ListenAddr) {
			return c, fmt.Errorf("LISTEN_ADDR (%s) is not loopback: HTTPS is required on non-loopback interfaces; "+
				"set TLS_CERT + TLS_KEY, pass --tls-self-signed (TLS_SELF_SIGNED=true), "+
				"bind to 127.0.0.1, or pass --insecure-http (ALLOW_INSECURE_HTTP=true) for a local reverse proxy", c.ListenAddr)
		}
		if c.AdminAddr != "" && !IsLoopbackAddr(c.AdminAddr) {
			return c, fmt.Errorf("ADMIN_ADDR (%s) is not loopback: HTTPS is required on non-loopback interfaces; "+
				"set TLS_CERT + TLS_KEY, pass --tls-self-signed (TLS_SELF_SIGNED=true), "+
				"bind to 127.0.0.1, or pass --insecure-http (ALLOW_INSECURE_HTTP=true) for a local reverse proxy", c.AdminAddr)
		}
	}

	return c, nil
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// parseFile reads a KEY=VALUE configuration file. Blank lines and # comments
// are ignored. Keys are normalized to UPPER_SNAKE_CASE so both LISTEN_ADDR
// and listen-addr work. Values may be single- or double-quoted.
func parseFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := map[string]string{}
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimSpace(rest)
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", lineNo)
		}
		k = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(k), "-", "_"))
		if k == "" {
			return nil, fmt.Errorf("line %d: empty key", lineNo)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		} else if i := strings.Index(v, " #"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
		out[k] = v
	}
	if err := sc.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
		return nil, err
	}
	return out, nil
}

// normalizeTeamDomain accepts "myteam", "myteam.cloudflareaccess.com" or a
// full https:// URL.
func normalizeTeamDomain(s string) string {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "https://"), "/")
	if s != "" && !strings.Contains(s, ".") {
		s += ".cloudflareaccess.com"
	}
	return s
}

// findAutoConfig returns the first config file found between the executable's
// own directory (<exe_dir>/submarine.conf) and DefaultConfigPath.
func findAutoConfig() string {
	return resolveAutoConfig(executableDir(), DefaultConfigPath)
}

func executableDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func resolveAutoConfig(exeDir, fallback string) string {
	if exeDir != "" {
		local := filepath.Join(exeDir, "submarine.conf")
		if _, err := os.Stat(local); err == nil {
			return local
		}
	}
	if fallback != "" {
		if _, err := os.Stat(fallback); err == nil {
			return fallback
		}
	}
	return ""
}
