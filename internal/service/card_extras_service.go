package service

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
	"github.com/wiz-jayyy/TeamBoard-be/internal/storage"
)

// PageResult is a page of items plus the cursor for the next page (nil = last page).
type PageResult[T any] struct {
	Data       []T   `json:"data"`
	NextCursor *uint `json:"next_cursor"`
}

// paginate fetches limit+1 rows: if we got the extra row, there is a next page.
func paginate[T any](items []T, limit int, idOf func(T) uint) PageResult[T] {
	res := PageResult[T]{Data: items}
	if len(items) > limit {
		res.Data = items[:limit]
		next := idOf(items[limit-1])
		res.NextCursor = &next
	}
	if res.Data == nil {
		res.Data = []T{}
	}
	return res
}

func clampLimit(limit int) int {
	if limit <= 0 || limit > 100 {
		return 20
	}
	return limit
}

// ---------- Comments ----------

type CommentService struct {
	comments repository.CommentRepository
	access   *Access
	emitter  *Emitter
}

func NewCommentService(c repository.CommentRepository, access *Access, emitter *Emitter) *CommentService {
	return &CommentService{comments: c, access: access, emitter: emitter}
}

func (s *CommentService) List(ctx context.Context, userID, cardID uint, before uint, limit int) (PageResult[models.Comment], error) {
	if _, err := s.access.Card(ctx, userID, cardID, RoleViewer); err != nil {
		return PageResult[models.Comment]{}, err
	}
	limit = clampLimit(limit)
	items, err := s.comments.ListByCard(ctx, cardID, repository.Page{Before: before, Limit: limit + 1})
	if err != nil {
		return PageResult[models.Comment]{}, err
	}
	return paginate(items, limit, func(c models.Comment) uint { return c.ID }), nil
}

func (s *CommentService) Create(ctx context.Context, userID, cardID uint, body string) (*models.Comment, error) {
	scope, err := s.access.Card(ctx, userID, cardID, RoleMember)
	if err != nil {
		return nil, err
	}
	if body, err = cleanText("comment", body, 1, 5000); err != nil {
		return nil, err
	}
	c := &models.Comment{CardID: cardID, AuthorID: userID, Body: body}
	if err := s.comments.Create(ctx, c); err != nil {
		return nil, err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "comment.created",
		EntityType: "comment", EntityID: c.ID, Data: map[string]any{"card_id": cardID, "excerpt": truncate(body, 80)}})
	return s.comments.GetByID(ctx, c.ID)
}

func (s *CommentService) Update(ctx context.Context, userID, commentID uint, body string) (*models.Comment, error) {
	scope, err := s.access.Comment(ctx, userID, commentID, RoleMember)
	if err != nil {
		return nil, err
	}
	if scope.OwnerID != userID {
		return nil, fmt.Errorf("%w: you can only edit your own comments", apperr.ErrForbidden)
	}
	if body, err = cleanText("comment", body, 1, 5000); err != nil {
		return nil, err
	}
	if err := s.comments.UpdateBody(ctx, commentID, body); err != nil {
		return nil, err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "comment.updated",
		EntityType: "comment", EntityID: commentID, Data: map[string]any{"card_id": scope.CardID}})
	return s.comments.GetByID(ctx, commentID)
}

func (s *CommentService) Delete(ctx context.Context, userID, commentID uint) error {
	scope, err := s.access.Comment(ctx, userID, commentID, RoleViewer)
	if err != nil {
		return err
	}
	if scope.OwnerID != userID && !scope.Role.AtLeast(RoleAdmin) {
		return fmt.Errorf("%w: you can only delete your own comments", apperr.ErrForbidden)
	}
	if err := s.comments.Delete(ctx, commentID); err != nil {
		return err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "comment.deleted",
		EntityType: "comment", EntityID: commentID, Data: map[string]any{"card_id": scope.CardID}})
	return nil
}

// ---------- Attachments ----------

var allowedContentTypes = []string{
	"image/", "text/plain", "text/csv", "text/markdown", "application/pdf", "application/zip",
	"application/json", "application/msword", "application/vnd.openxmlformats-officedocument.",
	"application/vnd.ms-excel", "application/vnd.ms-powerpoint",
}

func contentTypeAllowed(ct string) bool {
	for _, p := range allowedContentTypes {
		if strings.HasPrefix(ct, p) {
			return true
		}
	}
	return false
}

var unsafeFileChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// safeFileName keeps object keys clean: no slashes, spaces or odd characters.
func safeFileName(name string) string {
	name = unsafeFileChars.ReplaceAllString(filepath.Base(name), "_")
	if name == "" || name == "." || name == "_" {
		return "file"
	}
	return truncate(name, 100)
}

type AttachmentService struct {
	attachments repository.AttachmentRepository
	access      *Access
	emitter     *Emitter
	storage     *storage.Storage
	maxBytes    int64
}

func NewAttachmentService(a repository.AttachmentRepository, access *Access, emitter *Emitter,
	st *storage.Storage, maxBytes int64,
) *AttachmentService {
	return &AttachmentService{attachments: a, access: access, emitter: emitter, storage: st, maxBytes: maxBytes}
}

type UploadTicket struct {
	UploadURL string            `json:"upload_url"`
	ObjectKey string            `json:"object_key"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt time.Time         `json:"expires_at"`
}

// Presign is step 1 of an upload: check the request, then return a URL the
// browser can PUT the file to directly.
func (s *AttachmentService) Presign(ctx context.Context, userID, cardID uint, fileName, contentType string, size int64) (*UploadTicket, error) {
	if _, err := s.access.Card(ctx, userID, cardID, RoleMember); err != nil {
		return nil, err
	}
	if size <= 0 || size > s.maxBytes {
		return nil, invalid("file must be between 1 byte and %d MB", s.maxBytes/1024/1024)
	}
	if !contentTypeAllowed(contentType) {
		return nil, invalid("file type %q is not allowed", contentType)
	}
	key := fmt.Sprintf("cards/%d/%s/%s", cardID, uuid.NewString(), safeFileName(fileName))
	ttl := 10 * time.Minute
	url, err := s.storage.PresignPut(ctx, key, contentType, ttl)
	if err != nil {
		return nil, err
	}
	return &UploadTicket{
		UploadURL: url, ObjectKey: key,
		Headers:   map[string]string{"Content-Type": contentType},
		ExpiresAt: time.Now().Add(ttl),
	}, nil
}

// Confirm is step 2: the browser finished uploading; verify the file really
// exists and is within limits, then record it.
func (s *AttachmentService) Confirm(ctx context.Context, userID, cardID uint, objectKey, fileName, contentType string) (*models.Attachment, error) {
	scope, err := s.access.Card(ctx, userID, cardID, RoleMember)
	if err != nil {
		return nil, err
	}
	// The key must belong to this card, so nobody can attach someone else's file.
	if !strings.HasPrefix(objectKey, fmt.Sprintf("cards/%d/", cardID)) || strings.Contains(objectKey, "..") {
		return nil, invalid("invalid object key")
	}
	if !contentTypeAllowed(contentType) {
		return nil, invalid("file type %q is not allowed", contentType)
	}
	size, err := s.storage.Size(ctx, objectKey)
	if err != nil {
		return nil, invalid("upload not found; upload the file first")
	}
	if size > s.maxBytes {
		_ = s.storage.Delete(ctx, objectKey)
		return nil, invalid("file is larger than %d MB", s.maxBytes/1024/1024)
	}
	name, err := cleanText("file name", fileName, 1, 255)
	if err != nil {
		return nil, err
	}
	a := &models.Attachment{
		CardID: cardID, UploaderID: userID, FileName: name,
		ContentType: contentType, SizeBytes: size, ObjectKey: objectKey,
	}
	if err := s.attachments.Create(ctx, a); err != nil {
		return nil, err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "attachment.added",
		EntityType: "attachment", EntityID: a.ID, Data: map[string]any{"card_id": cardID, "file_name": name}})
	return s.attachments.GetByID(ctx, a.ID)
}

func (s *AttachmentService) DownloadURL(ctx context.Context, userID, attachmentID uint) (string, error) {
	if _, err := s.access.Attachment(ctx, userID, attachmentID, RoleViewer); err != nil {
		return "", err
	}
	a, err := s.attachments.GetByID(ctx, attachmentID)
	if err != nil {
		return "", err
	}
	return s.storage.PresignGet(ctx, a.ObjectKey, a.FileName, 5*time.Minute)
}

func (s *AttachmentService) Delete(ctx context.Context, userID, attachmentID uint) error {
	scope, err := s.access.Attachment(ctx, userID, attachmentID, RoleMember)
	if err != nil {
		return err
	}
	if scope.OwnerID != userID && !scope.Role.AtLeast(RoleAdmin) {
		return fmt.Errorf("%w: you can only delete your own attachments", apperr.ErrForbidden)
	}
	a, err := s.attachments.GetByID(ctx, attachmentID)
	if err != nil {
		return err
	}
	if err := s.attachments.Delete(ctx, attachmentID); err != nil {
		return err
	}
	if err := s.storage.Delete(ctx, a.ObjectKey); err != nil {
		slog.Warn("delete stored file failed", "key", a.ObjectKey, "error", err)
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "attachment.deleted",
		EntityType: "attachment", EntityID: attachmentID, Data: map[string]any{"card_id": scope.CardID, "file_name": a.FileName}})
	return nil
}

// ---------- Activity and search ----------

type FeedService struct {
	activities repository.ActivityRepository
	cards      repository.CardRepository
	access     *Access
}

func NewFeedService(a repository.ActivityRepository, c repository.CardRepository, access *Access) *FeedService {
	return &FeedService{activities: a, cards: c, access: access}
}

func (s *FeedService) BoardActivity(ctx context.Context, userID, boardID, before uint, limit int) (PageResult[models.Activity], error) {
	if _, err := s.access.Board(ctx, userID, boardID, RoleViewer); err != nil {
		return PageResult[models.Activity]{}, err
	}
	limit = clampLimit(limit)
	items, err := s.activities.ListByBoard(ctx, boardID, repository.Page{Before: before, Limit: limit + 1})
	if err != nil {
		return PageResult[models.Activity]{}, err
	}
	return paginate(items, limit, func(a models.Activity) uint { return a.ID }), nil
}

func (s *FeedService) WorkspaceActivity(ctx context.Context, userID, wsID, before uint, limit int) (PageResult[models.Activity], error) {
	if _, err := s.access.Workspace(ctx, userID, wsID, RoleViewer); err != nil {
		return PageResult[models.Activity]{}, err
	}
	limit = clampLimit(limit)
	items, err := s.activities.ListByWorkspace(ctx, wsID, repository.Page{Before: before, Limit: limit + 1})
	if err != nil {
		return PageResult[models.Activity]{}, err
	}
	return paginate(items, limit, func(a models.Activity) uint { return a.ID }), nil
}

// Search finds cards in a workspace. Each word matches as a prefix, so
// "desi rev" finds "Design review".
func (s *FeedService) Search(ctx context.Context, userID, wsID uint, q string) ([]models.Card, error) {
	if _, err := s.access.Workspace(ctx, userID, wsID, RoleViewer); err != nil {
		return nil, err
	}
	query := toPrefixTSQuery(q)
	if query == "" {
		return []models.Card{}, nil
	}
	return s.cards.Search(ctx, wsID, query, 20)
}

// toPrefixTSQuery turns user input into a safe tsquery like "desi:* & rev:*".
// Only letters and digits survive, so users can't inject tsquery syntax.
func toPrefixTSQuery(q string) string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(words) > 8 {
		words = words[:8]
	}
	for i, w := range words {
		words[i] = w + ":*"
	}
	return strings.Join(words, " & ")
}

// ---------- Due-date reminders ----------

type ReminderService struct {
	cards       repository.CardRepository
	users       repository.UserRepository
	emails      *Emails
	frontendURL string
}

func NewReminderService(c repository.CardRepository, u repository.UserRepository, e *Emails, frontendURL string) *ReminderService {
	return &ReminderService{cards: c, users: u, emails: e, frontendURL: frontendURL}
}

// Run checks every minute for cards due in the next 24 hours and emails their assignees.
func (s *ReminderService) Run(ctx context.Context) {
	slog.Info("reminder scheduler started")
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *ReminderService) tick(ctx context.Context) {
	due, err := s.cards.ClaimDueReminders(ctx, 24*time.Hour, 100)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("claim due reminders failed", "error", err)
		}
		return
	}
	for _, c := range due {
		u, err := s.users.GetByID(ctx, c.AssigneeID)
		if err != nil {
			continue
		}
		link := fmt.Sprintf("%s/b/%d?card=%d", s.frontendURL, c.BoardID, c.ID)
		s.emails.DueReminder(ctx, u.Email, c.Title, c.DueDate, link)
	}
	if len(due) > 0 {
		slog.Info("queued due-date reminders", "count", len(due))
	}
}
