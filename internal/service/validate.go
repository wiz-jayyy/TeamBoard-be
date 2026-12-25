package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{apperr.ErrValidation}, args...)...)
}

// cleanText trims a string and checks its length (in characters, not bytes).
func cleanText(field, value string, min, max int) (string, error) {
	v := strings.TrimSpace(value)
	n := utf8.RuneCountInString(v)
	if n < min {
		if min == 1 {
			return "", invalid("%s is required", field)
		}
		return "", invalid("%s must be at least %d characters", field, min)
	}
	if n > max {
		return "", invalid("%s must be at most %d characters", field, max)
	}
	return v, nil
}

func normalizeEmail(email string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(e)
	if err != nil || addr.Address != e {
		return "", invalid("email is not valid")
	}
	return e, nil
}

func validatePassword(p string) error {
	if utf8.RuneCountInString(p) < 8 {
		return invalid("password must be at least 8 characters")
	}
	if len(p) > 72 { // bcrypt ignores bytes after 72
		return invalid("password must be at most 72 bytes")
	}
	return nil
}

// Optional tells "field not sent" apart from "field sent as null".
//
//	{}                  -> Set=false             (leave unchanged)
//	{"due_date": null}  -> Set=true, Value=nil   (clear it)
//	{"due_date": "..."} -> Set=true, Value=&v    (set it)
type Optional[T any] struct {
	Set   bool
	Value *T
}

func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if bytes.Equal(b, []byte("null")) {
		o.Value = nil
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}
