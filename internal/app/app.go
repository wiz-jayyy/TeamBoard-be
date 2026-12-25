// Package app builds the whole application from its config: it creates the
// database and Redis clients, repositories, services and handlers, and wires
// them together (dependency injection by hand). Both the API server and the
// standalone worker start from here, and so do the integration tests.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"github.com/wiz-jayyy/TeamBoard-be/internal/auth"
	"github.com/wiz-jayyy/TeamBoard-be/internal/cache"
	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
	"github.com/wiz-jayyy/TeamBoard-be/internal/database"
	"github.com/wiz-jayyy/TeamBoard-be/internal/handler"
	"github.com/wiz-jayyy/TeamBoard-be/internal/jobs"
	"github.com/wiz-jayyy/TeamBoard-be/internal/mailer"
	"github.com/wiz-jayyy/TeamBoard-be/internal/observability"
	"github.com/wiz-jayyy/TeamBoard-be/internal/ratelimit"
	"github.com/wiz-jayyy/TeamBoard-be/internal/realtime"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
	"github.com/wiz-jayyy/TeamBoard-be/internal/router"
	"github.com/wiz-jayyy/TeamBoard-be/internal/service"
	"github.com/wiz-jayyy/TeamBoard-be/internal/storage"
)

type App struct {
	Cfg    config.Config
	DB     *gorm.DB
	Redis  *redis.Client
	Router *gin.Engine

	worker          *jobs.Worker
	reminders       *service.ReminderService
	broker          *realtime.Broker
	tracingShutdown func(context.Context) error
}

// Options lets tests replace parts of the app.
type Options struct {
	Mailer mailer.Mailer // default: SMTP from config
}

func New(ctx context.Context, cfg config.Config, opts Options) (*App, error) {
	tracingShutdown, err := observability.SetupTracing(ctx, cfg.OTLPEndpoint, cfg.Env)
	if err != nil {
		return nil, fmt.Errorf("tracing: %w", err)
	}

	// ----- Infrastructure -----
	db, err := database.Connect(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.MigrateOnStart {
		if err := database.Migrate(db); err != nil {
			return nil, fmt.Errorf("migrate: %w", err)
		}
	}

	redisOpts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	rdb := redis.NewClient(redisOpts)
	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("connect redis: %w", err)
	}

	store := storage.New(storage.Config{
		Endpoint: cfg.S3Endpoint, PublicEndpoint: cfg.S3PublicEndpoint, Region: cfg.S3Region,
		Bucket: cfg.S3Bucket, AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
	})
	bucketCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if err := store.EnsureBucket(bucketCtx); err != nil {
		// Not fatal: everything except attachments still works.
		slog.Warn("file storage unavailable; attachments will fail", "error", err)
	}
	cancel()

	// ----- Repositories -----
	users := repository.NewUserRepository(db)
	tokens := repository.NewTokenRepository(db)
	workspaces := repository.NewWorkspaceRepository(db)
	members := repository.NewMemberRepository(db)
	invites := repository.NewInvitationRepository(db)
	boards := repository.NewBoardRepository(db)
	lists := repository.NewListRepository(db)
	cards := repository.NewCardRepository(db)
	comments := repository.NewCommentRepository(db)
	attachments := repository.NewAttachmentRepository(db)
	activities := repository.NewActivityRepository(db)
	scopes := repository.NewScopeRepository(db)

	// ----- Shared building blocks -----
	tm := auth.NewTokenManager(cfg.JWTSecret, cfg.AccessTokenTTL)
	queue := jobs.NewQueue(rdb)
	emails := service.NewEmails(queue, cfg.FrontendURL)
	boardCache := cache.NewBoardCache(rdb, 5*time.Minute)
	broker := realtime.NewBroker(rdb, func(ctx context.Context, ids []uint) ([]realtime.PresenceUser, error) {
		us, err := users.GetByIDs(ctx, ids)
		out := make([]realtime.PresenceUser, 0, len(us))
		for _, u := range us {
			out = append(out, realtime.PresenceUser{ID: u.ID, Name: u.Name, AvatarURL: u.AvatarURL})
		}
		return out, err
	})
	emitter := service.NewEmitter(activities, boardCache, broker)
	access := service.NewAccess(members, scopes)

	// ----- Services -----
	authSvc := service.NewAuthService(users, tokens, workspaces, tm, emails, cfg.RefreshTokenTTL)
	wsSvc := service.NewWorkspaceService(workspaces, members, invites, users, access, emitter, emails)
	boardSvc := service.NewBoardService(boards, lists, cards, members, access, emitter, boardCache)
	commentSvc := service.NewCommentService(comments, access, emitter)
	attachSvc := service.NewAttachmentService(attachments, access, emitter, store, cfg.MaxUploadBytes)
	feedSvc := service.NewFeedService(activities, cards, access)
	reminders := service.NewReminderService(cards, users, emails, cfg.FrontendURL)

	// ----- HTTP -----
	engine := router.New(router.Deps{
		Cfg: cfg, Tokens: tm, Limiter: ratelimit.New(rdb), Redis: rdb,
		Handlers: router.Handlers{
			Health:     handler.NewHealthHandler(db, rdb),
			Auth:       handler.NewAuthHandler(authSvc, service.NewOAuthProviders(cfg), cfg),
			Workspace:  handler.NewWorkspaceHandler(wsSvc, feedSvc),
			Board:      handler.NewBoardHandler(boardSvc, feedSvc),
			Comment:    handler.NewCommentHandler(commentSvc),
			Attachment: handler.NewAttachmentHandler(attachSvc),
			Realtime:   handler.NewRealtimeHandler(broker, access, cfg.CORSOrigins),
		},
	})

	// ----- Background worker -----
	m := opts.Mailer
	if m == nil {
		m = mailer.NewSMTP(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPassword, cfg.SMTPFrom)
	}
	worker := jobs.NewWorker(queue, cfg.WorkerConcurrency)
	worker.Handle(service.JobSendEmail, func(ctx context.Context, job jobs.Job) error {
		var msg mailer.Message
		if err := json.Unmarshal(job.Payload, &msg); err != nil {
			return err
		}
		return m.Send(ctx, msg)
	})

	return &App{
		Cfg: cfg, DB: db, Redis: rdb, Router: engine,
		worker: worker, reminders: reminders, broker: broker,
		tracingShutdown: tracingShutdown,
	}, nil
}

// RunBackground starts the realtime broker and, when EMBEDDED_WORKER is
// true, the job worker and reminder scheduler. It returns immediately;
// everything stops when ctx is cancelled.
func (a *App) RunBackground(ctx context.Context) {
	go a.broker.Run(ctx)
	if a.Cfg.EmbeddedWorker {
		go func() { _ = a.RunWorker(ctx) }()
	}
}

// RunWorker runs the job worker and reminder scheduler until ctx is cancelled.
func (a *App) RunWorker(ctx context.Context) error {
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error { return a.worker.Run(ctx) })
	g.Go(func() error { a.reminders.Run(ctx); return nil })
	return g.Wait()
}

func (a *App) Close(ctx context.Context) {
	if sqlDB, err := a.DB.DB(); err == nil {
		_ = sqlDB.Close()
	}
	_ = a.Redis.Close()
	_ = a.tracingShutdown(ctx)
}
