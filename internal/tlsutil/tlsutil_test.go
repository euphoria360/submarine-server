package tlsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetupSelfSignedPersistsAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	opts := Options{
		SelfSigned: true,
		DataDir:    dir,
		ListenAddr: ":8080",
		ExtraSANs:  []string{"sync.lan", "192.168.1.50"},
	}

	cfg1, info1, err := Setup(opts)
	if err != nil {
		t.Fatal(err)
	}
	if cfg1 == nil || !info1.Enabled || info1.Mode != "self-signed" {
		t.Fatalf("unexpected info1: %+v", info1)
	}
	if info1.Fingerprint == "" {
		t.Fatal("expected non-empty SHA-256 fingerprint")
	}

	// Second call must load the persisted certificate rather than regenerating.
	_, info2, err := Setup(opts)
	if err != nil {
		t.Fatal(err)
	}
	if info2.Fingerprint != info1.Fingerprint {
		t.Fatalf("fingerprint changed on reload: %q != %q", info2.Fingerprint, info1.Fingerprint)
	}

	st, err := os.Stat(filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key.pem mode = %o, want 0600", st.Mode().Perm())
	}
}
