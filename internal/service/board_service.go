package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/cache"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
)

// BoardService covers boards, lists and cards: everything on the board screen.
type BoardService struct {
	boards  repository.BoardRepository
	lists   repository.ListRepository
	cards   repository.CardRepository
	members repository.MemberRepository
	access  *Access
	emitter *Emitter
	cache   *cache.BoardCache
}

func NewBoardService(b repository.BoardRepository, l repository.ListRepository, c repository.CardRepository,
	m repository.MemberRepository, access *Access, emitter *Emitter, cache *cache.BoardCache,
) *BoardService {
	return &BoardService{boards: b, lists: l, cards: c, members: m, access: access, emitter: emitter, cache: cache}
}

// ---------- Boards ----------

func (s *BoardService) ListBoards(ctx context.Context, userID, wsID uint) ([]models.Board, error) {
	if _, err := s.access.Workspace(ctx, userID, wsID, RoleViewer); err != nil {
		return nil, err
	}
	return s.boards.ListByWorkspace(ctx, wsID)
}

var defaultLists = []string{"To do", "In progress", "Done"}

func (s *BoardService) CreateBoard(ctx context.Context, userID, wsID uint, name, description string) (*models.Board, error) {
	scope, err := s.access.Workspace(ctx, userID, wsID, RoleMember)
	if err != nil {
		return nil, err
	}
	if name, err = cleanText("name", name, 1, 120); err != nil {
		return nil, err
	}
	if description, err = cleanText("description", description, 0, 1000); err != nil {
		return nil, err
	}
	b := &models.Board{WorkspaceID: wsID, Name: name, Description: description}
	if err := s.boards.Create(ctx, b); err != nil {
		return nil, err
	}
	for _, n := range defaultLists {
		if err := s.lists.Create(ctx, &models.List{BoardID: b.ID, Name: n}); err != nil {
			return nil, err
		}
	}
	scope.BoardID = b.ID
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "board.created",
		EntityType: "board", EntityID: b.ID, Data: map[string]any{"name": b.Name}})
	return b, nil
}

// GetBoard returns the full board as JSON, served from the Redis cache when
// possible. The permission check always runs first: the cache is per board,
// not per user, so we must never skip the check on a cache hit.
func (s *BoardService) GetBoard(ctx context.Context, userID, boardID uint) (data []byte, cacheHit bool, err error) {
	if _, err := s.access.Board(ctx, userID, boardID, RoleViewer); err != nil {
		return nil, false, err
	}
	if cached, ok := s.cache.Get(ctx, boardID); ok {
		return cached, true, nil
	}
	b, err := s.boards.GetDetail(ctx, boardID)
	if err != nil {
		return nil, false, err
	}
	// Always send [] rather than null, so the frontend can map over them.
	if b.Lists == nil {
		b.Lists = []models.List{}
	}
	for i := range b.Lists {
		if b.Lists[i].Cards == nil {
			b.Lists[i].Cards = []models.Card{}
		}
	}
	data, err = json.Marshal(b)
	if err != nil {
		return nil, false, err
	}
	s.cache.Set(ctx, boardID, data)
	return data, false, nil
}

func (s *BoardService) UpdateBoard(ctx context.Context, userID, boardID uint, name, description *string) (*models.Board, error) {
	scope, err := s.access.Board(ctx, userID, boardID, RoleMember)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if name != nil {
		v, err := cleanText("name", *name, 1, 120)
		if err != nil {
			return nil, err
		}
		fields["name"] = v
	}
	if description != nil {
		v, err := cleanText("description", *description, 0, 1000)
		if err != nil {
			return nil, err
		}
		fields["description"] = v
	}
	if len(fields) > 0 {
		if err := s.boards.UpdateFields(ctx, boardID, fields); err != nil {
			return nil, err
		}
		s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "board.updated",
			EntityType: "board", EntityID: boardID, Data: fields})
	}
	return s.boards.GetByID(ctx, boardID)
}

func (s *BoardService) DeleteBoard(ctx context.Context, userID, boardID uint) error {
	scope, err := s.access.Board(ctx, userID, boardID, RoleAdmin)
	if err != nil {
		return err
	}
	b, err := s.boards.GetByID(ctx, boardID)
	if err != nil {
		return err
	}
	if err := s.boards.Delete(ctx, boardID); err != nil {
		return err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "board.deleted",
		EntityType: "board", EntityID: boardID, Data: map[string]any{"name": b.Name}})
	return nil
}

// ---------- Lists ----------

func (s *BoardService) CreateList(ctx context.Context, userID, boardID uint, name string) (*models.List, error) {
	scope, err := s.access.Board(ctx, userID, boardID, RoleMember)
	if err != nil {
		return nil, err
	}
	if name, err = cleanText("name", name, 1, 120); err != nil {
		return nil, err
	}
	l := &models.List{BoardID: boardID, Name: name}
	if err := s.lists.Create(ctx, l); err != nil {
		return nil, err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "list.created",
		EntityType: "list", EntityID: l.ID, Data: map[string]any{"name": name}})
	return l, nil
}

func (s *BoardService) RenameList(ctx context.Context, userID, listID uint, name string) (*models.List, error) {
	scope, err := s.access.List(ctx, userID, listID, RoleMember)
	if err != nil {
		return nil, err
	}
	if name, err = cleanText("name", name, 1, 120); err != nil {
		return nil, err
	}
	if err := s.lists.Rename(ctx, listID, name); err != nil {
		return nil, err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "list.renamed",
		EntityType: "list", EntityID: listID, Data: map[string]any{"name": name}})
	return s.lists.GetByID(ctx, listID)
}

func (s *BoardService) MoveList(ctx context.Context, userID, listID uint, index int) (*models.List, error) {
	scope, err := s.access.List(ctx, userID, listID, RoleMember)
	if err != nil {
		return nil, err
	}
	l, err := s.lists.Move(ctx, listID, index)
	if err != nil {
		return nil, err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "list.moved",
		EntityType: "list", EntityID: listID, Data: map[string]any{"name": l.Name}})
	return l, nil
}

func (s *BoardService) DeleteList(ctx context.Context, userID, listID uint) error {
	scope, err := s.access.List(ctx, userID, listID, RoleMember)
	if err != nil {
		return err
	}
	l, err := s.lists.GetByID(ctx, listID)
	if err != nil {
		return err
	}
	if err := s.lists.Delete(ctx, listID); err != nil {
		return err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "list.deleted",
		EntityType: "list", EntityID: listID, Data: map[string]any{"name": l.Name}})
	return nil
}

// ---------- Cards ----------

func (s *BoardService) CreateCard(ctx context.Context, userID, listID uint, title string) (*models.Card, error) {
	scope, err := s.access.List(ctx, userID, listID, RoleMember)
	if err != nil {
		return nil, err
	}
	if title, err = cleanText("title", title, 1, 200); err != nil {
		return nil, err
	}
	c := &models.Card{BoardID: scope.BoardID, ListID: listID, Title: title, CreatedByID: userID}
	if err := s.cards.Create(ctx, c); err != nil {
		return nil, err
	}
	l, _ := s.lists.GetByID(ctx, listID)
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "card.created",
		EntityType: "card", EntityID: c.ID, Data: map[string]any{"title": title, "list": listName(l)}})
	return c, nil
}

func (s *BoardService) GetCard(ctx context.Context, userID, cardID uint) (*models.Card, error) {
	if _, err := s.access.Card(ctx, userID, cardID, RoleViewer); err != nil {
		return nil, err
	}
	return s.cards.GetDetail(ctx, cardID)
}

// CardUpdate holds the fields a client may change. Version is required: it
// must match the card's current version (optimistic locking).
type CardUpdate struct {
	Version     int
	Title       *string
	Description *string
	DueDate     Optional[time.Time]
	AssigneeID  Optional[uint]
}

func (s *BoardService) UpdateCard(ctx context.Context, userID, cardID uint, in CardUpdate) (*models.Card, error) {
	scope, err := s.access.Card(ctx, userID, cardID, RoleMember)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if in.Title != nil {
		v, err := cleanText("title", *in.Title, 1, 200)
		if err != nil {
			return nil, err
		}
		fields["title"] = v
	}
	if in.Description != nil {
		v, err := cleanText("description", *in.Description, 0, 10000)
		if err != nil {
			return nil, err
		}
		fields["description"] = v
	}
	if in.DueDate.Set {
		fields["due_date"] = in.DueDate.Value
		fields["reminder_sent_at"] = nil // a new due date deserves a new reminder
	}
	if in.AssigneeID.Set {
		if in.AssigneeID.Value != nil {
			// The assignee must belong to this workspace.
			if _, err := s.members.GetRole(ctx, scope.WorkspaceID, *in.AssigneeID.Value); err != nil {
				if errors.Is(err, apperr.ErrNotFound) {
					return nil, invalid("assignee is not a member of this workspace")
				}
				return nil, err
			}
		}
		fields["assignee_id"] = in.AssigneeID.Value
		fields["reminder_sent_at"] = nil
	}
	if len(fields) == 0 {
		return nil, invalid("nothing to update")
	}

	card, err := s.cards.Update(ctx, cardID, in.Version, fields)
	if errors.Is(err, apperr.ErrConflict) {
		return nil, errCardConflict
	}
	if err != nil {
		return nil, err
	}

	changed := make([]string, 0, len(fields))
	for k := range fields {
		if k != "reminder_sent_at" && k != "version" {
			changed = append(changed, strings.TrimSuffix(k, "_id"))
		}
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "card.updated",
		EntityType: "card", EntityID: cardID, Data: map[string]any{"title": card.Title, "fields": changed}})
	return card, nil
}

var errCardConflict = fmt.Errorf("%w: someone else changed this card; reload it and try again", apperr.ErrConflict)

func (s *BoardService) MoveCard(ctx context.Context, userID, cardID, toListID uint, index int) (*models.Card, error) {
	scope, err := s.access.Card(ctx, userID, cardID, RoleMember)
	if err != nil {
		return nil, err
	}
	target, err := s.access.List(ctx, userID, toListID, RoleMember)
	if err != nil {
		return nil, err
	}
	if target.BoardID != scope.BoardID {
		return nil, invalid("cards can only move within the same board")
	}
	card, fromListID, err := s.cards.Move(ctx, cardID, toListID, index)
	if err != nil {
		return nil, err
	}
	from, _ := s.lists.GetByID(ctx, fromListID)
	to, _ := s.lists.GetByID(ctx, toListID)
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "card.moved",
		EntityType: "card", EntityID: cardID, Data: map[string]any{
			"title": card.Title, "from_list": listName(from), "to_list": listName(to),
		}})
	return card, nil
}

func (s *BoardService) DeleteCard(ctx context.Context, userID, cardID uint) error {
	scope, err := s.access.Card(ctx, userID, cardID, RoleMember)
	if err != nil {
		return err
	}
	c, err := s.cards.GetByID(ctx, cardID)
	if err != nil {
		return err
	}
	if err := s.cards.Delete(ctx, cardID); err != nil {
		return err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: userID, Action: "card.deleted",
		EntityType: "card", EntityID: cardID, Data: map[string]any{"title": c.Title}})
	return nil
}

func listName(l *models.List) string {
	if l == nil {
		return ""
	}
	return l.Name
}
