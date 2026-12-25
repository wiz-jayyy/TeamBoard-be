// Package repository is the only layer that talks to the database.
// Services depend on the interfaces here, never on *gorm.DB directly.
package repository

import (
	"errors"

	"gorm.io/gorm"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
)

// mapErr converts GORM errors into app errors the other layers understand.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return apperr.ErrNotFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return apperr.ErrConflict
	default:
		return err
	}
}

// Page holds cursor-pagination input: return items with id < Before, newest first.
type Page struct {
	Before uint // 0 = start from the newest
	Limit  int
}

func (p Page) apply(db *gorm.DB) *gorm.DB {
	if p.Before > 0 {
		db = db.Where("id < ?", p.Before)
	}
	return db.Order("id DESC").Limit(p.Limit)
}
