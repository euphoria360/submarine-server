// Package tlsutil loads user-provided TLS keypairs or generates and persists
// a self-signed ECDSA P-256 certificate in the server data directory.
package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Info describes the active TLS configuration for logging and the admin Web UI.
type Info struct {
	Enabled     bool
	Mode        string // "disabled", "custom", "self-signed"
	CertPath    string
	KeyPath     string
	Fingerprint string
	NotAfter    time.Time
	SANs        []string
}

// Options controls how Setup prepares TLS.
type Options struct {
	CertPath   string
	KeyPath    string
	SelfSigned bool
	DataDir    string
	ListenAddr string
	AdminAddr  string
	ExtraSANs  []string
}

// Setup loads a custom keypair or generates/loads a persisted self-signed
// certificate. When TLS is disabled it returns (nil, Info{Mode: "disabled"}, nil).
func Setup(opts Options) (*tls.Config, Info, error) {
	if opts.CertPath != "" && opts.KeyPath != "" {
		return loadPair("custom", opts.CertPath, opts.KeyPath)
	}
	if !opts.SelfSigned {
		return nil, Info{Mode: "disabled"}, nil
	}

	dir := opts.DataDir
	if dir == "" {
		dir = "."
	}
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")

	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	if certErr == nil && keyErr == nil {
		return loadPair("self-signed", certPath, keyPath)
	}
	if !errors.Is(certErr, os.ErrNotExist) && certErr != nil {
		return nil, Info{}, fmt.Errorf("stat %s: %w", certPath, certErr)
	}
	if !errors.Is(keyErr, os.ErrNotExist) && keyErr != nil {
		return nil, Info{}, fmt.Errorf("stat %s: %w", keyPath, keyErr)
	}

	if err := generateSelfSigned(certPath, keyPath, opts); err != nil {
		return nil, Info{}, err
	}
	return loadPair("self-signed", certPath, keyPath)
}

func loadPair(mode, certPath, keyPath string) (*tls.Config, Info, error) {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, Info{}, fmt.Errorf("load TLS keypair (%s, %s): %w", certPath, keyPath, err)
	}
	if len(pair.Certificate) == 0 {
		return nil, Info{}, fmt.Errorf("no certificates found in %s", certPath)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, Info{}, fmt.Errorf("parse certificate %s: %w", certPath, err)
	}
	pair.Leaf = leaf

	var sans []string
	sans = append(sans, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		sans = append(sans, ip.String())
	}

	info := Info{
		Enabled:     true,
		Mode:        mode,
		CertPath:    certPath,
		KeyPath:     keyPath,
		Fingerprint: formatFingerprint(sha256.Sum256(leaf.Raw)),
		NotAfter:    leaf.NotAfter.UTC(),
		SANs:        sans,
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{pair},
		MinVersion:   tls.VersionTLS12,
	}
	return tlsCfg, info, nil
}

func generateSelfSigned(certPath, keyPath string, opts Options) error {
	if dir := filepath.Dir(certPath); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create TLS directory: %w", err)
		}
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate ECDSA key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("generate serial: %w", err)
	}

	dnsNames, ips := collectSANs(opts)
	now := time.Now().UTC()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "submarine-server",
			Organization: []string{"Submarine Self-Hosted"},
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return fmt.Errorf("create self-signed certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return fmt.Errorf("marshal private key: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", keyPath, err)
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		_ = os.Remove(keyPath)
		return fmt.Errorf("write %s: %w", certPath, err)
	}
	return nil
}

func collectSANs(opts Options) ([]string, []net.IP) {
	seenDNS := map[string]bool{}
	seenIP := map[string]bool{}
	var dns []string
	var ips []net.IP

	addDNS := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seenDNS[name] {
			return
		}
		seenDNS[name] = true
		dns = append(dns, name)
	}
	addIP := func(ip net.IP) {
		if ip == nil {
			return
		}
		k := ip.String()
		if seenIP[k] {
			return
		}
		seenIP[k] = true
		ips = append(ips, ip)
	}

	addDNS("localhost")
	addIP(net.ParseIP("127.0.0.1"))
	addIP(net.IPv6loopback)

	if host, err := os.Hostname(); err == nil && host != "" {
		addDNS(host)
		if !strings.Contains(host, ".") {
			addDNS(host + ".local")
		}
	}

	for _, addr := range []string{opts.ListenAddr, opts.AdminAddr} {
		if h, _, err := net.SplitHostPort(addr); err == nil && h != "" {
			if ip := net.ParseIP(h); ip != nil && !ip.IsUnspecified() {
				addIP(ip)
			} else if ip == nil {
				addDNS(h)
			}
		}
	}

	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && !ipNet.IP.IsLoopback() && !ipNet.IP.IsUnspecified() {
				addIP(ipNet.IP)
			}
		}
	}

	for _, s := range opts.ExtraSANs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if ip := net.ParseIP(s); ip != nil {
			addIP(ip)
		} else {
			addDNS(s)
		}
	}

	return dns, ips
}

func formatFingerprint(sum [32]byte) string {
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}
