package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
)

// ---------- Boards ----------

type BoardRepository interface {
	Create(ctx context.Context, b *models.Board) error
	GetByID(ctx context.Context, id uint) (*models.Board, error)
	GetDetail(ctx context.Context, id uint) (*models.Board, error)
	ListByWorkspace(ctx context.Context, workspaceID uint) ([]models.Board, error)
	UpdateFields(ctx context.Context, id uint, fields map[string]any) error
	Delete(ctx context.Context, id uint) error
}

type boardRepository struct{ db *gorm.DB }

func NewBoardRepository(db *gorm.DB) BoardRepository { return &boardRepository{db: db} }

func (r *boardRepository) Create(ctx context.Context, b *models.Board) error {
	return mapErr(r.db.WithContext(ctx).Create(b).Error)
}

func (r *boardRepository) GetByID(ctx context.Context, id uint) (*models.Board, error) {
	var b models.Board
	return &b, mapErr(r.db.WithContext(ctx).First(&b, id).Error)
}

// GetDetail loads a board with its lists, cards and assignees.
// Watch the SQL log: Preload runs one query per level (4 queries in total),
// no matter how many lists or cards there are. This avoids the N+1 problem.
func (r *boardRepository) GetDetail(ctx context.Context, id uint) (*models.Board, error) {
	var b models.Board
	err := r.db.WithContext(ctx).
		Preload("Lists", func(db *gorm.DB) *gorm.DB {
			return db.Order("position")
		}).
		Preload("Lists.Cards", func(db *gorm.DB) *gorm.DB {
			return db.Select(`cards.*,
				(SELECT count(*) FROM comments cm WHERE cm.card_id = cards.id AND cm.deleted_at IS NULL) AS comment_count,
				(SELECT count(*) FROM attachments a WHERE a.card_id = cards.id) AS attachment_count`).
				Order("position")
		}).
		Preload("Lists.Cards.Assignee").
		First(&b, id).Error
	return &b, mapErr(err)
}

func (r *boardRepository) ListByWorkspace(ctx context.Context, workspaceID uint) ([]models.Board, error) {
	var boards []models.Board
	err := r.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("name").Find(&boards).Error
	return boards, err
}

func (r *boardRepository) UpdateFields(ctx context.Context, id uint, fields map[string]any) error {
	return mapErr(r.db.WithContext(ctx).Model(&models.Board{ID: id}).Updates(fields).Error)
}

func (r *boardRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.Board{}, id).Error
}

// ---------- Lists ----------

type ListRepository interface {
	Create(ctx context.Context, l *models.List) error
	GetByID(ctx context.Context, id uint) (*models.List, error)
	Rename(ctx context.Context, id uint, name string) error
	Move(ctx context.Context, id uint, index int) (*models.List, error)
	Delete(ctx context.Context, id uint) error
}

type listRepository struct{ db *gorm.DB }

func NewListRepository(db *gorm.DB) ListRepository { return &listRepository{db: db} }

// lockRow takes a row lock (SELECT ... FOR UPDATE) on a parent row so that
// concurrent inserts/moves among its children run one after another.
func lockRow(tx *gorm.DB, dest any, id uint) error {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(dest, id).Error
}

// Create appends the list at the end of the board.
func (r *listRepository) Create(ctx context.Context, l *models.List) error {
	return mapErr(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockRow(tx, &models.Board{}, l.BoardID); err != nil {
			return err
		}
		var maxPos *float64
		if err := tx.Model(&models.List{}).Where("board_id = ?", l.BoardID).
			Select("max(position)").Scan(&maxPos).Error; err != nil {
			return err
		}
		l.Position = positionStep
		if maxPos != nil {
			l.Position = *maxPos + positionStep
		}
		return tx.Create(l).Error
	}))
}

func (r *listRepository) GetByID(ctx context.Context, id uint) (*models.List, error) {
	var l models.List
	return &l, mapErr(r.db.WithContext(ctx).First(&l, id).Error)
}

func (r *listRepository) Rename(ctx context.Context, id uint, name string) error {
	return r.db.WithContext(ctx).Model(&models.List{ID: id}).Update("name", name).Error
}

// Move puts the list at `index` (0-based) among the board's other lists.
func (r *listRepository) Move(ctx context.Context, id uint, index int) (*models.List, error) {
	var list models.List
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&list, id).Error; err != nil {
			return err
		}
		if err := lockRow(tx, &models.Board{}, list.BoardID); err != nil {
			return err
		}
		var siblings []models.List
		if err := tx.Where("board_id = ? AND id <> ?", list.BoardID, id).
			Order("position").Find(&siblings).Error; err != nil {
			return err
		}
		positions := make([]float64, len(siblings))
		for i, s := range siblings {
			positions[i] = s.Position
		}
		pos, ok := positionAt(positions, index)
		if !ok {
			positions = renumbered(len(siblings))
			for i, s := range siblings {
				if err := tx.Model(&models.List{}).Where("id = ?", s.ID).
					Update("position", positions[i]).Error; err != nil {
					return err
				}
			}
			pos, _ = positionAt(positions, index)
		}
		list.Position = pos
		return tx.Model(&list).Update("position", pos).Error
	})
	return &list, mapErr(err)
}

// Delete soft-deletes the list and all of its cards.
func (r *listRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("list_id = ?", id).Delete(&models.Card{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.List{}, id).Error
	})
}

// ---------- Cards ----------

// DueCard is a card whose due-date reminder should be sent.
type DueCard struct {
	ID         uint
	BoardID    uint
	Title      string
	DueDate    time.Time
	AssigneeID uint
}

type CardRepository interface {
	Create(ctx context.Context, c *models.Card) error
	GetByID(ctx context.Context, id uint) (*models.Card, error)
	GetDetail(ctx context.Context, id uint) (*models.Card, error)
	// Update applies fields only if the card still has `version`
	// (optimistic locking); otherwise it returns apperr.ErrConflict.
	Update(ctx context.Context, id uint, version int, fields map[string]any) (*models.Card, error)
	Move(ctx context.Context, id, toListID uint, index int) (card *models.Card, fromListID uint, err error)
	Delete(ctx context.Context, id uint) error
	Search(ctx context.Context, workspaceID uint, tsQuery string, limit int) ([]models.Card, error)
	ClaimDueReminders(ctx context.Context, within time.Duration, limit int) ([]DueCard, error)
}

type cardRepository struct{ db *gorm.DB }

func NewCardRepository(db *gorm.DB) CardRepository { return &cardRepository{db: db} }

// Create appends the card at the bottom of its list.
func (r *cardRepository) Create(ctx context.Context, c *models.Card) error {
	return mapErr(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockRow(tx, &models.List{}, c.ListID); err != nil {
			return err
		}
		var maxPos *float64
		if err := tx.Model(&models.Card{}).Where("list_id = ?", c.ListID).
			Select("max(position)").Scan(&maxPos).Error; err != nil {
			return err
		}
		c.Position = positionStep
		if maxPos != nil {
			c.Position = *maxPos + positionStep
		}
		c.Version = 1
		return tx.Create(c).Error
	}))
}

func (r *cardRepository) GetByID(ctx context.Context, id uint) (*models.Card, error) {
	var c models.Card
	return &c, mapErr(r.db.WithContext(ctx).First(&c, id).Error)
}

func (r *cardRepository) GetDetail(ctx context.Context, id uint) (*models.Card, error) {
	var c models.Card
	err := r.db.WithContext(ctx).
		Preload("Assignee").
		Preload("Attachments", func(db *gorm.DB) *gorm.DB { return db.Order("id DESC") }).
		Preload("Attachments.Uploader").
		First(&c, id).Error
	return &c, mapErr(err)
}

func (r *cardRepository) Update(ctx context.Context, id uint, version int, fields map[string]any) (*models.Card, error) {
	fields["version"] = gorm.Expr("version + 1")
	res := r.db.WithContext(ctx).Model(&models.Card{}).
		Where("id = ? AND version = ?", id, version).
		Updates(fields)
	if res.Error != nil {
		return nil, mapErr(res.Error)
	}
	if res.RowsAffected == 0 {
		// Either the card is gone, or someone else changed it first.
		if _, err := r.GetByID(ctx, id); err != nil {
			return nil, err
		}
		return nil, apperr.ErrConflict
	}
	return r.GetDetail(ctx, id)
}

// Move puts the card at `index` (0-based) in the target list.
func (r *cardRepository) Move(ctx context.Context, id, toListID uint, index int) (*models.Card, uint, error) {
	var card models.Card
	var fromListID uint
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&card, id).Error; err != nil {
			return err
		}
		fromListID = card.ListID

		var target models.List
		if err := lockRow(tx, &target, toListID); err != nil {
			return err
		}
		// Never allow moving a card onto another board (and maybe into a
		// workspace the user cannot access).
		if target.BoardID != card.BoardID {
			return apperr.ErrValidation
		}

		var siblings []models.Card
		if err := tx.Select("id", "position").
			Where("list_id = ? AND id <> ?", toListID, id).
			Order("position").Find(&siblings).Error; err != nil {
			return err
		}
		positions := make([]float64, len(siblings))
		for i, s := range siblings {
			positions[i] = s.Position
		}
		pos, ok := positionAt(positions, index)
		if !ok {
			positions = renumbered(len(siblings))
			for i, s := range siblings {
				if err := tx.Model(&models.Card{}).Where("id = ?", s.ID).
					Update("position", positions[i]).Error; err != nil {
					return err
				}
			}
			pos, _ = positionAt(positions, index)
		}
		card.ListID, card.Position = toListID, pos
		return tx.Model(&card).Updates(map[string]any{"list_id": toListID, "position": pos}).Error
	})
	return &card, fromListID, mapErr(err)
}

func (r *cardRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.Card{}, id).Error
}

// Search uses the generated tsvector column and its GIN index.
func (r *cardRepository) Search(ctx context.Context, workspaceID uint, tsQuery string, limit int) ([]models.Card, error) {
	var cards []models.Card
	err := r.db.WithContext(ctx).
		Select("cards.*"). // without this, joined columns like boards.id would overwrite cards.id
		Joins("JOIN boards ON boards.id = cards.board_id AND boards.deleted_at IS NULL").
		Joins("JOIN lists ON lists.id = cards.list_id AND lists.deleted_at IS NULL").
		Where("boards.workspace_id = ?", workspaceID).
		Where("cards.search @@ to_tsquery('simple', ?)", tsQuery).
		Order(clause.Expr{SQL: "ts_rank(cards.search, to_tsquery('simple', ?)) DESC", Vars: []any{tsQuery}}).
		Limit(limit).
		Find(&cards).Error
	return cards, err
}

// ClaimDueReminders marks cards due within `within` as reminded and returns
// them. FOR UPDATE SKIP LOCKED lets several worker instances run this at the
// same time without sending duplicate reminders.
func (r *cardRepository) ClaimDueReminders(ctx context.Context, within time.Duration, limit int) ([]DueCard, error) {
	var out []DueCard
	err := r.db.WithContext(ctx).Raw(`
		UPDATE cards SET reminder_sent_at = now()
		WHERE id IN (
			SELECT id FROM cards
			WHERE reminder_sent_at IS NULL AND assignee_id IS NOT NULL AND deleted_at IS NULL
			  AND due_date > now() AND due_date <= now() + make_interval(secs => ?)
			ORDER BY due_date
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, board_id, title, due_date, assignee_id`,
		within.Seconds(), limit).Scan(&out).Error
	return out, err
}
