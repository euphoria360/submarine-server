// Command submarine-server is a self-hostable sync server for the Submarine
// SSH client. Run with no arguments (or "serve") to start the server; the
// other subcommands administer the same database.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"code.reedpeople.com/tehgreedo/submarine-server/internal/admin"
	"code.reedpeople.com/tehgreedo/submarine-server/internal/api"
	"code.reedpeople.com/tehgreedo/submarine-server/internal/config"
	"code.reedpeople.com/tehgreedo/submarine-server/internal/logbuf"
	"code.reedpeople.com/tehgreedo/submarine-server/internal/mail"
	"code.reedpeople.com/tehgreedo/submarine-server/internal/store"
	"code.reedpeople.com/tehgreedo/submarine-server/internal/tlsutil"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `usage: submarine-server [flags] <command> [args]

Server:
  serve                         run the sync server (default)
  healthcheck                   exit 0 if the local server answers /health
  version                       print the version
  backup <file>                 write a consistent copy of the database (safe while serving)

Users:
  user list                     list users with storage usage
  user create <email>           create a user and print a password-setup code
  user reset-token <email>      print a password reset code
  user login-token <email>      print a one-time sign-in code
  user signout <email>          revoke every session of a user
  user disable <email>          block a user and sign out all their devices
  user enable <email>           unblock a user
  user delete <email>           delete a user and ALL their data (asks first)

Sign-up allowlist (used when SIGNUP=allowlist):
  allow list | add <email> | remove <email>

Flags (override environment variables and config file):
  -c, --config <path>           config file (default: /etc/submarine-server/submarine.conf if present)
  -p, --port <port>             override listening port (preserves host from LISTEN_ADDR)
  --listen <addr>               sync API listen address (e.g. 127.0.0.1:8080, :8443)
  --db <path>                   SQLite database path
  --base-path <prefix>          URL path prefix (e.g. /submarine)
  --signup <mode>               open | allowlist | closed
  --tls-cert <path>             PEM certificate file (requires --tls-key)
  --tls-key <path>              PEM private key file (requires --tls-cert)
  --tls-self-signed             generate and persist a self-signed cert in the data directory
  --tls-sans <list>             comma-separated extra hostnames/IPs for self-signed cert
  --insecure-http               allow plain HTTP on non-loopback interfaces (for Docker proxies)
  --trust-proxy-header <hdr>    client IP header (e.g. CF-Connecting-IP)
  --max-body-mb <n>             max request body size in MB
  --max-record-mb <n>           max single decoded record size in MB
  --server-name <name>          server name used in email subjects
  --smtp-host <host>            SMTP server hostname
  --smtp-port <port>            SMTP server port
  --smtp-security <mode>        starttls | tls | none
  --smtp-username <user>        SMTP username
  --smtp-password <pass>        SMTP password
  --smtp-from <addr>            SMTP sender address
  --admin-addr <addr>           admin web UI listen address (e.g. 127.0.0.1:8081)
  --admin-password <pass>       admin web UI Basic Auth password
  --cf-access-team-domain <d>   Cloudflare Access team domain
  --cf-access-aud <aud>         Cloudflare Access AUD tag
  --admin-insecure-no-auth      allow admin web UI without auth
  -v, --version                 print version and exit
  -h, --help                    show this help message
`

type cliOpts struct {
	configPath  string
	ov          config.Overrides
	showHelp    bool
	showVersion bool
}

func parseFlags(args []string, opts *cliOpts) ([]string, error) {
	fs := flag.NewFlagSet("submarine-server", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		cfgFile      string
		port         int
		listen       string
		dbPath       string
		basePath     string
		signup       string
		trustHeader  string
		maxBody      int
		maxRecord    int
		serverName   string
		smtpHost     string
		smtpPort     string
		smtpSec      string
		smtpUser     string
		smtpPass     string
		smtpFrom     string
		adminAddr    string
		adminPass    string
		cfTeam       string
		cfAUD        string
		adminNoAuth  bool
		tlsCert      string
		tlsKey       string
		tlsSelf      bool
		tlsSANs      string
		insecureHTTP bool
		help         bool
		ver          bool
	)

	fs.StringVar(&cfgFile, "c", "", "")
	fs.StringVar(&cfgFile, "config", "", "")
	fs.IntVar(&port, "p", 0, "")
	fs.IntVar(&port, "port", 0, "")
	fs.StringVar(&listen, "listen", "", "")
	fs.StringVar(&dbPath, "db", "", "")
	fs.StringVar(&basePath, "base-path", "", "")
	fs.StringVar(&signup, "signup", "", "")
	fs.StringVar(&trustHeader, "trust-proxy-header", "", "")
	fs.IntVar(&maxBody, "max-body-mb", 0, "")
	fs.IntVar(&maxRecord, "max-record-mb", 0, "")
	fs.StringVar(&serverName, "server-name", "", "")
	fs.StringVar(&smtpHost, "smtp-host", "", "")
	fs.StringVar(&smtpPort, "smtp-port", "", "")
	fs.StringVar(&smtpSec, "smtp-security", "", "")
	fs.StringVar(&smtpUser, "smtp-username", "", "")
	fs.StringVar(&smtpPass, "smtp-password", "", "")
	fs.StringVar(&smtpFrom, "smtp-from", "", "")
	fs.StringVar(&adminAddr, "admin-addr", "", "")
	fs.StringVar(&adminPass, "admin-password", "", "")
	fs.StringVar(&cfTeam, "cf-access-team-domain", "", "")
	fs.StringVar(&cfAUD, "cf-access-aud", "", "")
	fs.BoolVar(&adminNoAuth, "admin-insecure-no-auth", false, "")
	fs.StringVar(&tlsCert, "tls-cert", "", "")
	fs.StringVar(&tlsKey, "tls-key", "", "")
	fs.BoolVar(&tlsSelf, "tls-self-signed", false, "")
	fs.StringVar(&tlsSANs, "tls-sans", "", "")
	fs.BoolVar(&insecureHTTP, "insecure-http", false, "")
	fs.BoolVar(&help, "h", false, "")
	fs.BoolVar(&help, "help", false, "")
	fs.BoolVar(&ver, "v", false, "")
	fs.BoolVar(&ver, "version", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			opts.showHelp = true
			return nil, nil
		}
		return nil, err
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "c", "config":
			opts.configPath = cfgFile
		case "p", "port":
			v := port
			opts.ov.Port = &v
		case "listen":
			v := listen
			opts.ov.ListenAddr = &v
		case "db":
			v := dbPath
			opts.ov.DBPath = &v
		case "base-path":
			v := basePath
			opts.ov.BasePath = &v
		case "signup":
			v := signup
			opts.ov.Signup = &v
		case "trust-proxy-header":
			v := trustHeader
			opts.ov.TrustProxyHeader = &v
		case "max-body-mb":
			v := maxBody
			opts.ov.MaxBodyMB = &v
		case "max-record-mb":
			v := maxRecord
			opts.ov.MaxRecordMB = &v
		case "server-name":
			v := serverName
			opts.ov.ServerName = &v
		case "smtp-host":
			v := smtpHost
			opts.ov.SMTPHost = &v
		case "smtp-port":
			v := smtpPort
			opts.ov.SMTPPort = &v
		case "smtp-security":
			v := smtpSec
			opts.ov.SMTPSecurity = &v
		case "smtp-username":
			v := smtpUser
			opts.ov.SMTPUsername = &v
		case "smtp-password":
			v := smtpPass
			opts.ov.SMTPPassword = &v
		case "smtp-from":
			v := smtpFrom
			opts.ov.SMTPFrom = &v
		case "admin-addr":
			v := adminAddr
			opts.ov.AdminAddr = &v
		case "admin-password":
			v := adminPass
			opts.ov.AdminPassword = &v
		case "cf-access-team-domain":
			v := cfTeam
			opts.ov.AccessTeamDomain = &v
		case "cf-access-aud":
			v := cfAUD
			opts.ov.AccessAUD = &v
		case "admin-insecure-no-auth":
			v := adminNoAuth
			opts.ov.AdminNoAuth = &v
		case "tls-cert":
			v := tlsCert
			opts.ov.TLSCert = &v
		case "tls-key":
			v := tlsKey
			opts.ov.TLSKey = &v
		case "tls-self-signed":
			v := tlsSelf
			opts.ov.TLSSelfSigned = &v
		case "tls-sans":
			v := tlsSANs
			opts.ov.TLSSANs = &v
		case "insecure-http":
			v := insecureHTTP
			opts.ov.AllowInsecureHTTP = &v
		case "h", "help":
			opts.showHelp = true
		case "v", "version":
			opts.showVersion = true
		}
	})

	return fs.Args(), nil
}

func main() {
	var opts cliOpts
	rem, err := parseFlags(os.Args[1:], &opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if opts.showHelp {
		fmt.Print(usage)
		return
	}
	if opts.showVersion {
		fmt.Println(version)
		return
	}

	cmd := "serve"
	var args []string
	if len(rem) > 0 {
		cmd, args = rem[0], rem[1:]
		args, err = parseFlags(args, &opts)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		if opts.showHelp {
			fmt.Print(usage)
			return
		}
		if opts.showVersion {
			fmt.Println(version)
			return
		}
	}

	switch cmd {
	case "version":
		fmt.Println(version)
		return
	case "help":
		fmt.Print(usage)
		return
	}

	cfg, err := config.Load(opts.configPath, opts.ov)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	switch cmd {
	case "serve":
		err = serve(cfg)
	case "healthcheck":
		err = healthcheck(cfg)
	case "user":
		err = withStore(cfg, func(st *store.Store) error { return userCmd(st, args) })
	case "allow":
		err = withStore(cfg, func(st *store.Store) error { return allowCmd(st, args) })
	case "backup":
		err = withStore(cfg, func(st *store.Store) error { return backupCmd(st, args) })
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func serve(cfg config.Config) error {
	logRing := logbuf.New(200)
	log := slog.New(logbuf.NewTeeHandler(slog.NewTextHandler(os.Stdout, nil), logRing))

	tlsCfg, tlsInfo, err := tlsutil.Setup(tlsutil.Options{
		CertPath:   cfg.TLSCert,
		KeyPath:    cfg.TLSKey,
		SelfSigned: cfg.TLSSelfSigned,
		DataDir:    filepath.Dir(cfg.DBPath),
		ListenAddr: cfg.ListenAddr,
		AdminAddr:  cfg.AdminAddr,
		ExtraSANs:  cfg.TLSSANs,
	})
	if err != nil {
		return err
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	var outbox *mail.Outbox
	var mailer mail.Mailer
	if cfg.SMTPEnabled() {
		mailer = mail.SMTPMailer{Cfg: cfg.SMTP}
	} else {
		outbox = mail.NewOutbox(50)
		mailer = mail.LogMailer{Log: log, Outbox: outbox}
	}
	srv := api.New(cfg, st, mailer, log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go srv.RunJanitor(ctx)

	servers := []*http.Server{{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		TLSConfig:         tlsCfg,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}}
	log.Info("starting submarine-server", "version", version, "addr", cfg.ListenAddr, "db", cfg.DBPath,
		"base_path", cfg.BasePath, "signup", cfg.Signup, "tls", tlsInfo.Mode,
		"smtp", cfg.SMTPEnabled(), "trust_proxy_header", cfg.TrustProxyHeader)
	if tlsInfo.Enabled {
		log.Info("TLS enabled", "mode", tlsInfo.Mode, "cert", tlsInfo.CertPath,
			"expires", tlsInfo.NotAfter.Format(time.RFC3339), "sha256", tlsInfo.Fingerprint)
	}
	if !cfg.SMTPEnabled() {
		log.Warn("SMTP_HOST not set: auth emails (with their codes) are written to this log instead")
	}

	if cfg.AdminAddr != "" {
		servers = append(servers, &http.Server{
			Addr:              cfg.AdminAddr,
			Handler:           admin.New(cfg, st, log, version, tlsInfo, outbox, logRing).Handler(),
			TLSConfig:         tlsCfg,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       time.Minute,
			WriteTimeout:      time.Minute,
			IdleTimeout:       2 * time.Minute,
		})
		log.Info("admin UI enabled", "addr", cfg.AdminAddr, "tls", tlsInfo.Mode,
			"cloudflare_access", cfg.AccessEnabled(), "password", cfg.AdminPassword != "")
		if !cfg.AccessEnabled() && cfg.AdminPassword == "" {
			log.Warn("admin UI has NO authentication (ADMIN_INSECURE_NO_AUTH=true); keep its port private")
		}
	}

	errc := make(chan error, len(servers))
	for _, s := range servers {
		go func() {
			if tlsCfg != nil {
				errc <- s.ListenAndServeTLS("", "")
			} else {
				errc <- s.ListenAndServe()
			}
		}()
	}
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []error
	for _, s := range servers {
		errs = append(errs, s.Shutdown(shutdownCtx))
	}
	return errors.Join(errs...)
}

// healthcheck lets a FROM-scratch container (no curl) run a HEALTHCHECK.
func healthcheck(cfg config.Config) error {
	host, port, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	scheme := "http"
	client := http.Client{Timeout: 5 * time.Second}
	if cfg.TLSEnabled() {
		scheme = "https"
		client.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}
	}
	resp, err := client.Get(scheme + "://" + net.JoinHostPort(host, port) + cfg.BasePath + "/health")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health returned %s", resp.Status)
	}
	return nil
}

func withStore(cfg config.Config, fn func(*store.Store) error) error {
	if _, err := os.Stat(cfg.DBPath); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no database at %s (set DB_PATH, or start the server once to create it)", cfg.DBPath)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	return fn(st)
}

func emailArg(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("expected exactly one email argument")
	}
	email := api.NormalizeEmail(args[0])
	if email == "" {
		return "", fmt.Errorf("invalid email %q", args[0])
	}
	return email, nil
}

func confirm(prompt string) bool {
	fmt.Print(prompt + " [y/N] ")
	var answer string
	fmt.Scanln(&answer)
	return strings.EqualFold(strings.TrimSpace(answer), "y")
}
