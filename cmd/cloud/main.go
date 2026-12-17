package main

import (
	"context"
	"flag"
	"github.com/Venusystem/venus-guard/internal/cloud"
	"github.com/Venusystem/venus-guard/internal/notify"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	bootstrap := flag.Bool("bootstrap", false, "provision company, site and agent from environment then exit")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	s, e := cloud.Open(ctx, os.Getenv("DATABASE_URL"))
	if e != nil {
		log.Fatal(e)
	}
	defer s.DB.Close()
	env := os.Getenv
	if *bootstrap {
		if e = s.Bootstrap(ctx, env("COMPANY_ID"), env("SITE_ID"), env("AGENT_ID"), env("VENUS_VIEWER_TOKEN"), env("VENUS_AGENT_TOKEN"), env("ALERT_EMAIL"), env("ALERT_PHONE")); e != nil {
			log.Fatal(e)
		}
		log.Print("provisioned")
		return
	}
	senders := map[string]notify.Sender{}
	if env("SMTP_ADDRESS") != "" {
		senders["email"] = notify.SMTP{Address: env("SMTP_ADDRESS"), Username: env("SMTP_USERNAME"), Password: env("SMTP_PASSWORD"), From: env("SMTP_FROM")}
	}
	if env("SMS_URL") != "" {
		senders["sms"] = notify.SMSHTTP{URL: env("SMS_URL"), Token: env("SMS_TOKEN")}
	}
	done := make(chan struct{})
	go func() { defer close(done); s.Background(ctx, senders) }()
	addr := env("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := &http.Server{Addr: addr, Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() {
		<-ctx.Done()
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		server.Shutdown(shutdown)
	}()
	if e = server.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		log.Print(e)
	}
	cancel()
	<-done
}
