// Command server runs the vabobd chat backend: Go API + WebSocket + media
// worker on port 8567 (requirements §2). Frontend is apps/web.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"vabobd.chat/backend/internal/chat"
	"vabobd.chat/backend/internal/config"
	"vabobd.chat/backend/internal/httpapi"
	"vabobd.chat/backend/internal/mailer"
	"vabobd.chat/backend/internal/media"
	"vabobd.chat/backend/internal/push"
	"vabobd.chat/backend/internal/ratelimit"
	"vabobd.chat/backend/internal/s3"
	"vabobd.chat/backend/internal/store"
	"vabobd.chat/backend/internal/ws"
)

func main() {
	// Used by the Docker HEALTHCHECK (see Dockerfile).
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8567"
		}
		resp, err := http.Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	cfg := config.Load()
	if cfg.JWTSecret == "" {
		log.Error("JWT_SECRET is not set; refusing to start")
		os.Exit(1)
	}
	if cfg.DatabaseURL == "" {
		log.Error("DATABASE_URL is not set; refusing to start")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("postgres connect failed", "err", err)
		os.Exit(1)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		log.Error("migrations failed", "err", err)
		os.Exit(1)
	}
	log.Info("migrations applied")

	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword, DB: 0,
	})
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Error("redis connect failed", "err", err)
		os.Exit(1)
	}

	// Mailer: Brevo when configured, log-only stub otherwise (§4).
	var m mailer.Mailer = &mailer.LogMailer{Log: log}
	if cfg.BrevoAPIKey != "" {
		m = mailer.NewBrevo(cfg.BrevoAPIKey, cfg.BrevoSender)
		log.Info("brevo mailer enabled")
	} else {
		log.Warn("BREVO_API_KEY not set: using log-only mailer (dev mode)")
	}

	// R2: disabled when credentials are absent; attachment endpoints 503.
	var s3c *s3.Client
	if cfg.R2AccountID != "" && cfg.R2AccessKeyID != "" && cfg.R2SecretAccessKey != "" && cfg.R2Bucket != "" {
		s3c = &s3.Client{AccountID: cfg.R2AccountID, AccessKey: cfg.R2AccessKeyID,
			SecretKey: cfg.R2SecretAccessKey, Bucket: cfg.R2Bucket,
			HTTP: &http.Client{Timeout: 60 * time.Second}}
	} else {
		log.Warn("R2 credentials not set: media endpoints will return 503")
	}

	hub := ws.NewHub(rdb, log)
	// Presence: on going offline persist last_seen_at (§7). Visibility
	// (accepted conv only, reciprocal toggle) is enforced by the
	// presence broadcaster below.
	hub.OnPresenceChange = func(userID uuid.UUID, online bool) {
		if !online {
			_ = st.SetLastSeen(context.Background(), userID, time.Now())
		}
		go broadcastPresence(context.Background(), st, hub, userID, online)
	}
	go hub.Subscribe(ctx)

	limiter := &ratelimit.Limiter{Store: &ratelimit.RedisStore{Client: rdb}}
	tickets := &ws.RedisTicketStore{Client: rdb}

	var worker *media.Worker
	mediaJobs := make(chan media.Job, 128)
	if s3c != nil {
		worker = media.NewWorker(st, s3c, log, cfg.MediaWorkers)
		go func() {
			for j := range mediaJobs {
				worker.Enqueue(j)
			}
		}()
	}

	var pushSender *push.Sender
	if cfg.VAPIDPublicKey != "" && cfg.VAPIDPrivateKey != "" {
		pushSender = push.NewSender(st, cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject, log)
		pushSender.HasLiveWS = hub.HasConnections
	} else {
		log.Warn("VAPID keys not set: push endpoints will return 503")
	}

	chatSvc := chat.NewService(st, rdb, hub, pushSender, mediaJobs)
	if s3c != nil {
		chatSvc.SignURLs = func(ctx context.Context, a store.Attachment) (string, string, error) {
			if a.ImageKey == nil {
				return "", "", nil
			}
			u, err := s3c.Presign(http.MethodGet, *a.ImageKey, time.Hour, nil)
			if err != nil {
				return "", "", err
			}
			var t string
			if a.ThumbKey != nil {
				t, _ = s3c.Presign(http.MethodGet, *a.ThumbKey, time.Hour, nil)
			}
			return u, t, nil
		}
	}

	api := httpapi.New(cfg, st, rdb, hub, chatSvc, tickets, limiter, m, s3c, worker, pushSender, log)
	wsHandler := &ws.Handler{Hub: hub, Chat: chatSvc, Store: st, Tickets: tickets,
		Limiter: limiter, Origins: cfg.AllowedOrigins, Log: log}

	mux := http.NewServeMux()
	mux.Handle("/ws", wsHandler)
	mux.Handle("/", api)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Info("vabobd chat backend listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	log.Info("shutdown complete")
}

// broadcastPresence sends a presence event to the other member of each
// accepted conversation, only when the reciprocal show_presence toggle
// allows it (§7): if either user has it off, neither sees the other.
func broadcastPresence(ctx context.Context, st *store.Store, hub *ws.Hub, userID uuid.UUID, online bool) {
	me, err := st.GetUserByID(ctx, userID)
	if err != nil || !me.ShowPresence {
		return
	}
	convs, err := st.ListConversations(ctx, userID)
	if err != nil {
		return
	}
	for _, c := range convs {
		if c.Status != "accepted" {
			continue
		}
		otherID, err := st.OtherMember(ctx, c.ID, userID)
		if err != nil {
			continue
		}
		other, err := st.GetUserByID(ctx, otherID)
		if err != nil || !other.ShowPresence {
			continue
		}
		payload := map[string]any{
			"user_id": userID.String(), "online": online,
		}
		if !online && me.LastSeenAt != nil {
			payload["last_seen_at"] = me.LastSeenAt
		}
		_ = hub.Publish(ctx, otherID, ws.MarshalEvent("presence", payload))
	}
}
