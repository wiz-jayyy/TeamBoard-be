package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
)

func TestToPrefixTSQuery(t *testing.T) {
	tests := []struct{ in, want string }{
		{"design", "design:*"},
		{"Design Review", "design:* & review:*"},
		{"  ", ""},
		{"'):* | !", ""},                   // tsquery syntax is stripped
		{"a&b|c", "a:* & b:* & c:*"},       // operators become separators
		{"привет мир", "привет:* & мир:*"}, // unicode letters are kept
		{"1 2 3 4 5 6 7 8 9 10", "1:* & 2:* & 3:* & 4:* & 5:* & 6:* & 7:* & 8:*"},
	}
	for _, tt := range tests {
		if got := toPrefixTSQuery(tt.in); got != tt.want {
			t.Errorf("toPrefixTSQuery(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestOptionalDistinguishesMissingFromNull(t *testing.T) {
	var body struct {
		A Optional[int] `json:"a"`
		B Optional[int] `json:"b"`
		C Optional[int] `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"b": null, "c": 7}`), &body); err != nil {
		t.Fatal(err)
	}
	if body.A.Set {
		t.Error("a was not sent, so Set should be false")
	}
	if !body.B.Set || body.B.Value != nil {
		t.Error("b was sent as null: want Set=true, Value=nil")
	}
	if !body.C.Set || body.C.Value == nil || *body.C.Value != 7 {
		t.Error("c was sent as 7")
	}
}

func TestCleanText(t *testing.T) {
	if v, err := cleanText("name", "  Ada  ", 1, 10); err != nil || v != "Ada" {
		t.Errorf("got %q, %v", v, err)
	}
	if _, err := cleanText("name", "   ", 1, 10); !errors.Is(err, apperr.ErrValidation) {
		t.Errorf("blank should fail validation, got %v", err)
	}
	// Length counts characters, not bytes: 5 emoji = 5 characters.
	if _, err := cleanText("name", "😀😀😀😀😀", 1, 5); err != nil {
		t.Errorf("5 emoji should fit in 5 characters: %v", err)
	}
	if _, err := cleanText("name", "abcdef", 1, 5); !errors.Is(err, apperr.ErrValidation) {
		t.Error("too long should fail")
	}
}

func TestNormalizeEmail(t *testing.T) {
	if e, err := normalizeEmail("  Ada@Example.COM "); err != nil || e != "ada@example.com" {
		t.Errorf("got %q, %v", e, err)
	}
	for _, bad := range []string{"", "nope", "Ada <ada@example.com>", "a@"} {
		if _, err := normalizeEmail(bad); err == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestRoleAtLeast(t *testing.T) {
	tests := []struct {
		role, min Role
		want      bool
	}{
		{RoleOwner, RoleAdmin, true},
		{RoleAdmin, RoleAdmin, true},
		{RoleMember, RoleAdmin, false},
		{RoleViewer, RoleMember, false},
		{RoleViewer, RoleViewer, true},
		{Role("hacker"), RoleViewer, false},
	}
	for _, tt := range tests {
		if got := tt.role.AtLeast(tt.min); got != tt.want {
			t.Errorf("%s.AtLeast(%s) = %v, want %v", tt.role, tt.min, got, tt.want)
		}
	}
}

func TestPaginate(t *testing.T) {
	ids := func(n int) []uint {
		out := make([]uint, n)
		for i := range out {
			out[i] = uint(100 - i)
		}
		return out
	}
	id := func(v uint) uint { return v }

	page := paginate(ids(4), 3, id) // got limit+1 rows -> there is a next page
	if len(page.Data) != 3 || page.NextCursor == nil || *page.NextCursor != 98 {
		t.Errorf("want 3 items and cursor 98, got %v %v", page.Data, page.NextCursor)
	}
	last := paginate(ids(2), 3, id)
	if len(last.Data) != 2 || last.NextCursor != nil {
		t.Errorf("want last page without cursor, got %v %v", last.Data, last.NextCursor)
	}
	if empty := paginate[uint](nil, 3, id); empty.Data == nil {
		t.Error("empty page should be [] not null")
	}
}

func TestSafeFileName(t *testing.T) {
	tests := map[string]string{
		"report.pdf":       "report.pdf",
		"../../etc/passwd": "passwd",
		"my file (1).png":  "my_file_1_.png",
		"":                 "file",
		"résumé.docx":      "r_sum_.docx",
	}
	for in, want := range tests {
		if got := safeFileName(in); got != want {
			t.Errorf("safeFileName(%q) = %q, want %q", in, got, want)
		}
	}
}
