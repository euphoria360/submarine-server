package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPrecedenceAndFileParsing(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "submarine.conf")
	err := os.WriteFile(conf, []byte(`
# Sample config
LISTEN_ADDR = 127.0.0.1:9000
db-path = "/var/lib/submarine/sub.db"
SIGNUP = 'open'
export MAX_BODY_MB = 30 # inline comment
ADMIN_ADDR = 127.0.0.1:9091
ADMIN_PASSWORD = secret
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	// Env overrides config file; CLI overrides env.
	t.Setenv("DB_PATH", "/tmp/env.db")
	port := 9443
	cfg, err := Load(conf, Overrides{Port: &port})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:9443" {
		t.Fatalf("ListenAddr = %q, want 127.0.0.1:9443", cfg.ListenAddr)
	}
	if cfg.DBPath != "/tmp/env.db" {
		t.Fatalf("DBPath = %q, want /tmp/env.db", cfg.DBPath)
	}
	if cfg.Signup != SignupOpen {
		t.Fatalf("Signup = %q, want open", cfg.Signup)
	}
	if cfg.MaxBodyBytes != 30<<20 {
		t.Fatalf("MaxBodyBytes = %d, want %d", cfg.MaxBodyBytes, 30<<20)
	}
	if cfg.AdminAddr != "127.0.0.1:9091" || cfg.AdminPassword != "secret" {
		t.Fatalf("Admin = (%q, %q)", cfg.AdminAddr, cfg.AdminPassword)
	}
}

func TestLoadMissingExplicitConfigFails(t *testing.T) {
	if _, err := Load("/nonexistent/submarine.conf", Overrides{}); err == nil {
		t.Fatal("expected error for missing explicit config path")
	}
}

func TestTLSValidation(t *testing.T) {
	// Default :8080 (non-loopback) without TLS or ALLOW_INSECURE_HTTP must fail.
	if _, err := Load("", Overrides{}); err == nil {
		t.Fatal("expected error for non-loopback :8080 without TLS")
	}

	// Loopback without TLS succeeds.
	loop := "127.0.0.1:8080"
	if _, err := Load("", Overrides{ListenAddr: &loop}); err != nil {
		t.Fatalf("loopback without TLS failed: %v", err)
	}

	// Non-loopback ADMIN_ADDR with loopback LISTEN_ADDR must fail without TLS.
	admin := ":8081"
	adminPW := "pw"
	if _, err := Load("", Overrides{ListenAddr: &loop, AdminAddr: &admin, AdminPassword: &adminPW}); err == nil {
		t.Fatal("expected error for non-loopback ADMIN_ADDR without TLS")
	}

	// Escape hatch allows non-loopback HTTP.
	insecure := true
	if _, err := Load("", Overrides{AdminAddr: &admin, AdminPassword: &adminPW, AllowInsecureHTTP: &insecure}); err != nil {
		t.Fatalf("insecure-http escape hatch failed: %v", err)
	}

	// Self-signed enables non-loopback HTTPS.
	selfSigned := true
	if _, err := Load("", Overrides{AdminAddr: &admin, AdminPassword: &adminPW, TLSSelfSigned: &selfSigned}); err != nil {
		t.Fatalf("self-signed TLS failed: %v", err)
	}
}

func TestResolveAutoConfig(t *testing.T) {
	exeDir := t.TempDir()
	etcDir := t.TempDir()
	etcFile := filepath.Join(etcDir, "submarine.conf")
	if err := os.WriteFile(etcFile, []byte("SIGNUP=open\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Falls back to etcFile when exeDir has no submarine.conf.
	if got := resolveAutoConfig(exeDir, etcFile); got != etcFile {
		t.Fatalf("got %q, want %q", got, etcFile)
	}
	// Prefers <exeDir>/submarine.conf when present.
	localFile := filepath.Join(exeDir, "submarine.conf")
	if err := os.WriteFile(localFile, []byte("SIGNUP=closed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveAutoConfig(exeDir, etcFile); got != localFile {
		t.Fatalf("got %q, want %q", got, localFile)
	}
}
