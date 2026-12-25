package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
)

func TestRespondErrorMapsAppErrorsToStatusCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{fmt.Errorf("%w: name is required", apperr.ErrValidation), 400, "validation_error", "validation failed: name is required"},
		{apperr.ErrUnauthorized, 401, "unauthorized", "unauthorized"},
		{apperr.ErrForbidden, 403, "forbidden", "forbidden"},
		{apperr.ErrNotFound, 404, "not_found", "resource not found"},
		{apperr.ErrConflict, 409, "conflict", "conflict"},
		// Unknown errors become 500 and their details are hidden.
		{errors.New("pq: connection refused to 10.0.0.5"), 500, "internal_error", "something went wrong"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)

			respondError(c, tt.err)

			var body ErrorResponse
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != tt.wantStatus || body.Error != tt.wantCode || body.Message != tt.wantMsg {
				t.Errorf("got %d %+v; want %d %s %q", w.Code, body, tt.wantStatus, tt.wantCode, tt.wantMsg)
			}
		})
	}
}

func TestIDParam(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/cards/:id", func(c *gin.Context) {
		if id, ok := idParam(c, "id"); ok {
			c.JSON(200, gin.H{"id": id})
		}
	})
	tests := map[string]int{"/cards/42": 200, "/cards/0": 400, "/cards/-1": 400, "/cards/abc": 400}
	for path, want := range tests {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s: status %d, want %d", path, w.Code, want)
		}
	}
}
