// Command api runs the SafeTrace Version 1 server: Trip Mode only.
//
// The earlier endpoints (blackbox upload, user search, timers, incident
// reports, open contact lists) are not served in Version 1. Their code is
// still in internal/ but nothing registers it.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/adedejiosvaldo/safetrace/backend/internal/config"
	"github.com/adedejiosvaldo/safetrace/backend/internal/sms"
	"github.com/adedejiosvaldo/safetrace/backend/internal/tripmode"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := tripmode.NewPGStore(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("postgres: %v", err)
	}
	defer store.Close()

	sender, err := sms.New(sms.Config{
		Provider:         cfg.SMSProvider,
		TwilioAccountSID: cfg.TwilioAccountSID,
		TwilioAuthToken:  cfg.TwilioAuthToken,
		TwilioFrom:       cfg.SMSFrom,
		Fallback:         cfg.SMSFallback,
		SMSGateURL:       cfg.SMSGateURL,
		SMSGateUser:      cfg.SMSGateUser,
		SMSGatePassword:  cfg.SMSGatePassword,
		TermiiAPIKey:     cfg.TermiiAPIKey,
		TermiiSenderID:   cfg.SMSFrom,
		TermiiChannel:    cfg.TermiiChannel,
		TermiiBaseURL:    cfg.TermiiBaseURL,
	})
	if err != nil {
		log.Fatalf("sms: %v", err)
	}
	if sender.Name() == "log" {
		log.Println("SMS_PROVIDER=log: texts are printed here, not sent")
	}

	corridors, err := tripmode.LoadCorridors(cfg.CorridorsFile)
	if err != nil {
		log.Fatalf("corridors: %v", err)
	}

	svc := tripmode.NewService(store, sender, corridors)
	go svc.RunWatchdog(ctx, cfg.WatchdogInterval)

	if cfg.InviteCode == "" {
		log.Println("warning: INVITE_CODE is empty, so anyone who finds the server can register")
	}

	router := gin.Default()
	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "service": "safetrace", "version": "1-trip-mode"})
	})
	(&tripmode.HTTP{Svc: svc, InviteCode: cfg.InviteCode}).Routes(router.Group("/v1"))

	srv := &http.Server{Addr: ":" + cfg.Port, Handler: router, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("SafeTrace Trip Mode listening on :%s (sms=%s, watchdog every %s)", cfg.Port, sender.Name(), cfg.WatchdogInterval)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	svc.Wait()
	_ = os.Stdout.Sync()
}
