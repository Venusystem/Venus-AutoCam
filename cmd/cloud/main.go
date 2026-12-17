package main

import (
	"context"
	"encoding/base64"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Venusystem/venus-guard/internal/cloud"
	"github.com/Venusystem/venus-guard/internal/notify"
)

func main() {
	bootstrap := flag.Bool("bootstrap", false, "provision a development company, site and agent from environment then exit")
	bootstrapAdmin := flag.Bool("bootstrap-admin", false, "create or reset the platform administrator from PLATFORM_ADMIN_EMAIL/PASSWORD then exit")
	migrateOnly := flag.Bool("migrate-only", false, "apply database migrations then exit")
	flag.Parse()
	env := os.Getenv
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	s, err := cloud.Open(ctx, env("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer s.DB.Close()
	s.Config = cloud.Config{
		CookieSecure:     env("COOKIE_SECURE") != "false",
		PublicBaseURL:    env("PUBLIC_BASE_URL"),
		SMSWebhookSecret: env("SMS_WEBHOOK_SECRET"),
	}
	s.Config.SMSCostMicros, _ = strconv.ParseInt(env("SMS_COST_MICROS"), 10, 64)
	if k := env("UPDATE_SIGNING_PUBLIC_KEY"); k != "" {
		if s.Config.UpdatePublicKey, err = base64.StdEncoding.DecodeString(k); err != nil {
			log.Fatal("UPDATE_SIGNING_PUBLIC_KEY must be base64")
		}
	}

	switch {
	case *migrateOnly:
		log.Print("migrations applied")
		return
	case *bootstrapAdmin:
		if err = s.BootstrapAdmin(ctx, env("PLATFORM_ADMIN_EMAIL"), env("PLATFORM_ADMIN_NAME"), env("PLATFORM_ADMIN_PASSWORD")); err != nil {
			log.Fatal(err)
		}
		log.Print("platform administrator ready")
		return
	case *bootstrap:
		if err = s.Bootstrap(ctx, env("COMPANY_ID"), env("SITE_ID"), env("AGENT_ID"), env("VENUS_VIEWER_TOKEN"), env("VENUS_AGENT_TOKEN"), env("ALERT_EMAIL"), env("ALERT_PHONE")); err != nil {
			log.Fatal(err)
		}
		log.Print("provisioned")
		return
	}

	senders := map[string]notify.Sender{}
	if env("SMTP_ADDRESS") != "" {
		senders["email"] = notify.SMTP{Address: env("SMTP_ADDRESS"), Username: env("SMTP_USERNAME"), Password: env("SMTP_PASSWORD"), From: env("SMTP_FROM")}
	}
	if env("SMS_URL") != "" {
		senders["sms"] = notify.SMSHTTP{URL: env("SMS_URL"), Token: env("SMS_TOKEN"), DefaultCostMicros: s.Config.SMSCostMicros}
	}
	if !s.Config.CookieSecure {
		log.Print("WARNING: COOKIE_SECURE=false; only acceptable for local HTTP development")
	}
	done := make(chan struct{})
	go func() { defer close(done); s.Background(ctx, senders) }()
	addr := env("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := &http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		server.Shutdown(shutdown)
	}()
	log.Printf("Venus Guard cloud listening on %s", addr)
	if err = server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Print(err)
	}
	cancel()
	<-done
}
