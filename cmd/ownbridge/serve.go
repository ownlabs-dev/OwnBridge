package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ownlabs-dev/sesam/v2"

	"github.com/ownlabs-dev/ownbridge/internal/api"
	"github.com/ownlabs-dev/ownbridge/internal/bridge"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/imapdriver"
	"github.com/ownlabs-dev/ownbridge/internal/mail/jmapdriver"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/oauth"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
	"github.com/ownlabs-dev/ownbridge/internal/webui"
)

type serveFlags struct {
	data, listen, publicURL, trustedProxies, logFormat string
	allowPrivateHosts                                  bool
}

func serveFlagSet(f *serveFlags, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&f.data, "data", "/var/lib/ownbridge", "data directory: database and secret key")
	fs.StringVar(&f.listen, "listen", ":8080", "address of the web interface, the API and the MCP endpoints (plain HTTP, meant to sit behind a reverse proxy)")
	fs.StringVar(&f.publicURL, "public-url", "", "address OwnBridge is reached at, e.g. https://bridge.example.com; needed for OAuth and for the MCP addresses shown in the web interface")
	fs.BoolVar(&f.allowPrivateHosts, "allow-private-hosts", false, "allow mail servers on loopback or private network addresses (for test setups and servers in your own network)")
	fs.StringVar(&f.trustedProxies, "trusted-proxies", "", "addresses or CIDRs of reverse proxies whose X-Forwarded-For and X-Forwarded-Proto are believed, separated by commas")
	fs.StringVar(&f.logFormat, "log-format", "text", "log format: text or json")
	return fs
}

// cleanPublicURL checks -public-url: "" or an http(s) address without a
// path, returned without a trailing slash.
func cleanPublicURL(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%q is not an address like https://bridge.example.com (no path)", v)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func logHandler(format string, out io.Writer) (slog.Handler, error) {
	switch format {
	case "text", "":
		return slog.NewTextHandler(out, nil), nil
	case "json":
		return slog.NewJSONHandler(out, nil), nil
	}
	return nil, fmt.Errorf("-log-format must be text or json, not %q", format)
}

func runServe(args []string, stderr io.Writer) error {
	var f serveFlags
	fs := serveFlagSet(&f, stderr)
	if err := parseFlags(fs, args, os.LookupEnv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("serve takes no arguments, got %q", fs.Args())
	}
	lh, err := logHandler(f.logFormat, stderr)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(lh))
	publicURL, err := cleanPublicURL(f.publicURL)
	if err != nil {
		return fmt.Errorf("-public-url (%s): %w", envName("public-url"), err)
	}
	if publicURL == "" {
		slog.Warn("no public address set (-public-url): programs cannot connect with OAuth and the web interface shows MCP addresses without the host")
	}
	trusted, err := api.ParseTrustedProxies(f.trustedProxies)
	if err != nil {
		return fmt.Errorf("-trusted-proxies: %w", err)
	}
	data, err := filepath.Abs(f.data)
	if err != nil {
		return err
	}
	if err := prepareDataDir(data); err != nil {
		return err
	}
	lock, err := lockDataDir(data)
	if errors.Is(err, errDataDirInUse) {
		return fmt.Errorf("%s is in use by another ownbridge serve", data)
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	st, err := store.Open(filepath.Join(data, dbFile))
	if err != nil {
		return err
	}
	defer st.Close()
	box, err := secrets.Open(data)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	guard := netguard.Policy{AllowPrivate: f.allowPrivateHosts}
	if f.allowPrivateHosts {
		slog.Warn("mail servers on private network addresses are allowed (-allow-private-hosts)")
	}
	// IMAP connections are pooled per account, in memory only; closed on
	// the way out.
	pool := imap.NewPool(imap.Dialer{Guard: guard})
	defer pool.Close()
	imapDriver := &imapdriver.Service{Pool: pool, SMTPGuard: guard}
	// JMAP accounts: one signed-in client per account, kept in memory.
	jmapDriver := &jmapdriver.Service{Guard: guard}

	// OAuth for MCP programs needs the public address (issuer and the
	// spaces' addresses); its plugin runs on control's sesam instance.
	var oa *oauth.Server
	var plugins []sesam.Plugin
	var svc *control.Service
	if publicURL != "" {
		oa, err = oauth.New(oauth.Options{PublicURL: publicURL, Spaces: spaceKind(&svc)})
		if err != nil {
			return err
		}
		plugins = append(plugins, oa.Plugin())
	}
	svc, err = control.New(ctx, control.Config{Store: st, Secrets: box, PublicURL: publicURL, AuthPlugins: plugins})
	if err != nil {
		return err
	}
	// The mail drivers by protocol; an account whose protocol has none
	// answers that its server does not offer the tools.
	accounts := &bridge.Accounts{Control: svc, Guard: guard, Pool: pool,
		Drivers: map[string]mail.Driver{mail.ProtocolIMAP: imapDriver, mail.ProtocolJMAP: jmapDriver}}
	// The out-of-office reply of IMAP accounts: ManageSieve, tested with
	// the account and used when the test found the vacation extension.
	accounts.Vacation = bridge.ManageSieve
	svc.OnAccountChanged(accounts.Forget)
	svc.OnAccountChanged(jmapDriver.Forget)
	svc.SetRemote(&bridge.Remote{Guard: guard, Sieve: bridge.TestSieve, JMAP: bridge.TestJMAP, DiscoverJMAP: bridge.DiscoverJMAP})
	svc.SetSender(&bridge.Sender{Accounts: accounts})
	if code := svc.SetupCode(); code != "" {
		// The only way to the first user: whoever can read this log runs
		// the server anyway.
		slog.Warn("OwnBridge is not set up yet: open it in the browser and enter this setup code to create the first user", "setup_code", code)
	}
	controlDone := make(chan struct{})
	go func() {
		defer close(controlDone)
		svc.Run(ctx)
	}()

	apiSrv := &api.Server{
		Control:        svc,
		Build:          webui.Build(webui.FS()),
		TrustedProxies: trusted,
		InsecureHTTP:   strings.HasPrefix(publicURL, "http://"),
	}
	mcpOpts := mcpd.Options{Control: svc, Backend: &mcpd.Backend{Accounts: accounts}, Version: version, ClientIP: apiSrv.ClientIP}
	oauthDone := make(chan struct{})
	if oa != nil {
		oa.Attach(svc, apiSrv.SessionSecret, apiSrv.ClientIP)
		apiSrv.OAuthConsent = oa.ConsentHandler(api.ActorOf)
		mcpOpts.OAuth = oa
		go func() {
			defer close(oauthDone)
			oa.Run(ctx)
		}()
	} else {
		close(oauthDone)
	}
	deps := mountDeps{Control: svc, API: apiSrv, PublicURL: publicURL, AllowPrivateHosts: f.allowPrivateHosts, Version: version,
		MCP: mcpd.New(mcpOpts), OAuth: oa}
	httpSrv := newHTTPServer(f.listen, handler(deps, webui.Handler(webui.FS())))
	ln, err := net.Listen("tcp", f.listen)
	if err != nil {
		stop()
		<-controlDone
		<-oauthDone
		return fmt.Errorf("-listen: %w", err)
	}
	httpDone := make(chan error, 1)
	go func() { httpDone <- httpSrv.Serve(ln) }()
	slog.Info("ownbridge started", "version", version, "data", data, "listen", ln.Addr().String(), "public_url", publicURL)

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-httpDone:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("web listener: %w", err)
		}
	}
	stop()
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(sctx)
	<-controlDone
	<-oauthDone
	slog.Info("ownbridge stopped")
	return runErr
}

// spaceKind looks up a space's kind by slug for internal/oauth through
// control. OAuth's plugin has to exist before control (control sets it up
// on its sesam instance), so it gets the service through svc, which is
// set before the listener starts and anything asks.
func spaceKind(svc **control.Service) oauth.SpaceKind {
	return func(ctx context.Context, slug string) (string, bool, error) {
		return (*svc).SpaceKindBySlug(ctx, slug)
	}
}
