package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"github.com/arran4/wall/internal/wall"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

func env(n, d string) string {
	if v, ok := os.LookupEnv(n); ok {
		return v
	}
	return d
}
func run(args []string) error {
	// Never let the generated flag parser echo a mistakenly supplied token.
	for _, arg := range args {
		if strings.Contains(arg, "wall_cli_") || strings.Contains(arg, "wall_agent_cli_") || strings.Contains(arg, "wall_job_") {
			return fmt.Errorf("do not pass Wall credentials as command arguments; use auth login")
		}
	}
	if len(args) > 0 && (args[0] == "auth" || args[0] == "post" || args[0] == "attachment" || args[0] == "skill" || args[0] == "job" || args[0] == "agent" || args[0] == "scenario" || args[0] == "help" || args[0] == "--help") {
		return runClient(args)
	}
	if len(args) > 0 && args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("wall serve", flag.ContinueOnError)
	data := fs.String("data-dir", env("WALL_DATA_DIR", "./data"), "private SQLite data directory")
	listen := fs.String("listen", env("WALL_LISTEN", "127.0.0.1:8080"), "listen address")
	public := fs.String("base-url", env("WALL_BASE_URL", "http://127.0.0.1:8080"), "external origin")
	sd, e := strconv.ParseBool(env("WALL_COOKIE_SECURE", "false"))
	if e != nil {
		return e
	}
	secure := fs.Bool("cookie-secure", sd, "secure cookies")
	rememberDuration, e := time.ParseDuration(env("WALL_REMEMBER_DURATION", wall.DefaultRememberDuration.String()))
	if e != nil {
		return fmt.Errorf("invalid WALL_REMEMBER_DURATION: %w", e)
	}
	remember := fs.Duration("remember-duration", rememberDuration, "persistent sign-in lifetime (opt-in)")
	postLimit, e := strconv.Atoi(env("WALL_MAX_POST_BYTES", strconv.Itoa(wall.DefaultPostMaxBytes)))
	if e != nil {
		return fmt.Errorf("invalid WALL_MAX_POST_BYTES: %w", e)
	}
	maxPostBytes := fs.Int("max-post-bytes", postLimit, "maximum UTF-8 bytes per comment")
	limits := wall.DefaultAttachmentLimits()
	fileLimit, e := strconv.ParseInt(env("WALL_ATTACHMENT_MAX_FILE_BYTES", strconv.FormatInt(limits.MaxFileBytes, 10)), 10, 64)
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_MAX_FILE_BYTES: %w", e)
	}
	totalLimit, e := strconv.ParseInt(env("WALL_ATTACHMENT_MAX_TOTAL_BYTES", strconv.FormatInt(limits.MaxTotalBytes, 10)), 10, 64)
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_MAX_TOTAL_BYTES: %w", e)
	}
	countLimit, e := strconv.Atoi(env("WALL_ATTACHMENT_MAX_FILES", strconv.Itoa(limits.MaxFiles)))
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_MAX_FILES: %w", e)
	}
	stagedLimit, e := strconv.ParseInt(env("WALL_ATTACHMENT_MAX_STAGED_BYTES", strconv.FormatInt(limits.MaxStagedBytes, 10)), 10, 64)
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_MAX_STAGED_BYTES: %w", e)
	}
	stagedCount, e := strconv.Atoi(env("WALL_ATTACHMENT_MAX_STAGED_UPLOADS", strconv.Itoa(limits.MaxStagedUploads)))
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_MAX_STAGED_UPLOADS: %w", e)
	}
	browserTransfer, e := strconv.ParseInt(env("WALL_ATTACHMENT_BROWSER_TRANSFER_BYTES", strconv.FormatInt(limits.BrowserTransferLimit, 10)), 10, 64)
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_BROWSER_TRANSFER_BYTES: %w", e)
	}
	attachmentTimeout, e := time.ParseDuration(env("WALL_ATTACHMENT_TIMEOUT", limits.Timeout.String()))
	if e != nil {
		return fmt.Errorf("invalid WALL_ATTACHMENT_TIMEOUT: %w", e)
	}
	fileBytes := fs.Int64("attachment-max-file-bytes", fileLimit, "max bytes per browser attachment")
	totalBytes := fs.Int64("attachment-max-total-bytes", totalLimit, "optional total attachment bytes per post (0 disables)")
	maxFiles := fs.Int("attachment-max-files", countLimit, "optional maximum files per post (0 disables)")
	stagedBytes := fs.Int64("attachment-max-staged-bytes", stagedLimit, "bytes reserved by resumable uploads per tenant store")
	stagedUploads := fs.Int("attachment-max-staged-uploads", stagedCount, "active resumable upload capacity per tenant store")
	browserTransferBytes := fs.Int64("attachment-browser-transfer-bytes", browserTransfer, "maximum direct multipart file bytes; larger browser batches stage separately")
	timeout := fs.Duration("attachment-timeout", attachmentTimeout, "browser attachment transfer deadline")
	if e = fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unknown args")
	}
	if e = os.MkdirAll(*data, 0700); e != nil {
		return e
	}
	db, e := sql.Open("sqlite", filepath.Join(*data, "wall.sqlite"))
	if e != nil {
		return e
	}
	defer db.Close()
	store, e := wall.OpenStore(db)
	if e != nil {
		return e
	}
	if e = os.Chmod(filepath.Join(*data, "wall.sqlite"), 0600); e != nil {
		return e
	}
	tok := strings.TrimSpace(os.Getenv("WALL_BOOTSTRAP_TOKEN"))
	if tok == "" {
		if b, e := os.ReadFile("/run/secrets/wall_bootstrap"); e == nil {
			tok = strings.TrimSpace(string(b))
		}
	}
	app, e := wall.NewInstallation(store, wall.Config{MaxPostBytes: *maxPostBytes, BaseURL: *public, CookieSecure: *secure, BootstrapToken: tok, Version: version, RememberDuration: *remember, Attachments: wall.AttachmentLimits{MaxFileBytes: *fileBytes, MaxTotalBytes: *totalBytes, MaxFiles: *maxFiles, MaxStagedBytes: *stagedBytes, MaxStagedUploads: *stagedUploads, BrowserTransferLimit: *browserTransferBytes, Timeout: *timeout}}, *data)
	if e != nil {
		return e
	}
	defer app.Close()
	srv := &http.Server{Addr: *listen, Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	pruneDone := make(chan struct{})
	go func() {
		defer close(pruneDone)
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if e := app.PruneExpiredUploads(); e != nil {
					slog.Warn("Expired upload cleanup failed")
				}
			}
		}
	}()
	timerDone := make(chan struct{})
	go func() {
		defer close(timerDone)
		app.RunTimedActions(ctx)
	}()
	eventDone := make(chan struct{})
	go func() { defer close(eventDone); app.RunOutboundEvents(ctx) }()
	defer func() { stop(); <-pruneDone; <-timerDone; <-eventDone }()
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	slog.Info("Wall listening", "address", *listen, "version", version)
	if e = srv.ListenAndServe(); e != nil && !errors.Is(e, http.ErrServerClosed) {
		return e
	}
	return nil
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		slog.Error("Wall stopped", "error", e)
		os.Exit(1)
	}
}
