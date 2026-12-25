package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/wiz-jayyy/TeamBoard-be/internal/cache"
	"github.com/wiz-jayyy/TeamBoard-be/internal/jobs"
	"github.com/wiz-jayyy/TeamBoard-be/internal/mailer"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/realtime"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
)

// Change describes something that happened, e.g. "card.moved".
type Change struct {
	Scope      repository.Scope
	ActorID    uint
	Action     string
	EntityType string
	EntityID   uint
	Data       map[string]any
}

// Emitter is the single place that reacts to every change:
//  1. writes an activity-feed row,
//  2. invalidates the board's cache,
//  3. pushes a realtime event to everyone viewing the board.
//
// These are side effects: if one fails we log it rather than failing the
// user's request, because the change itself was already saved.
type Emitter struct {
	activities repository.ActivityRepository
	cache      *cache.BoardCache
	pub        realtime.Publisher
}

func NewEmitter(a repository.ActivityRepository, c *cache.BoardCache, p realtime.Publisher) *Emitter {
	return &Emitter{activities: a, cache: c, pub: p}
}

func (e *Emitter) Emit(ctx context.Context, ch Change) {
	data, _ := json.Marshal(ch.Data)
	if ch.Data == nil {
		data = []byte("{}")
	}
	act := &models.Activity{
		WorkspaceID: ch.Scope.WorkspaceID,
		ActorID:     ch.ActorID,
		Action:      ch.Action,
		EntityType:  ch.EntityType,
		EntityID:    ch.EntityID,
		Data:        data,
	}
	if ch.Scope.BoardID != 0 {
		act.BoardID = &ch.Scope.BoardID
	}
	if err := e.activities.Create(ctx, act); err != nil {
		slog.Error("record activity failed", "error", err, "action", ch.Action)
	}

	if ch.Scope.BoardID == 0 {
		return
	}
	e.cache.Invalidate(ctx, ch.Scope.BoardID)
	e.pub.Publish(ctx, realtime.Event{
		Type:    ch.Action,
		BoardID: ch.Scope.BoardID,
		ActorID: ch.ActorID,
		Data:    ch.Data,
	})
}

// ---------- Email notifications ----------

const JobSendEmail = "send_email"

// Emails queues emails as background jobs: the request returns immediately
// and a slow or failing SMTP server is retried by the worker.
type Emails struct {
	q           jobs.Enqueuer
	frontendURL string
}

func NewEmails(q jobs.Enqueuer, frontendURL string) *Emails {
	return &Emails{q: q, frontendURL: frontendURL}
}

func (e *Emails) send(ctx context.Context, msg mailer.Message) {
	if err := e.q.Enqueue(ctx, JobSendEmail, msg); err != nil {
		slog.Error("enqueue email failed", "error", err, "subject", msg.Subject)
	}
}

func (e *Emails) VerifyEmail(ctx context.Context, u *models.User, token string) {
	e.send(ctx, mailer.VerifyEmail(u.Email, u.Name, e.frontendURL+"/verify-email?token="+token))
}

func (e *Emails) ResetPassword(ctx context.Context, u *models.User, token string) {
	e.send(ctx, mailer.ResetPassword(u.Email, e.frontendURL+"/reset-password?token="+token))
}

func (e *Emails) Invitation(ctx context.Context, to, inviter, workspace, role, token string) {
	e.send(ctx, mailer.Invitation(to, inviter, workspace, role, e.frontendURL+"/invite/"+token))
}

func (e *Emails) DueReminder(ctx context.Context, to, title string, due time.Time, link string) {
	e.send(ctx, mailer.DueReminder(to, title, due, link))
}
