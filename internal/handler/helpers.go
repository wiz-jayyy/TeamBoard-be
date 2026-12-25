// Package handler is the HTTP layer: parse the request, call a service, write JSON.
// Handlers contain no business rules and never touch the database.
package handler

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/middleware"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
)

// ErrorResponse is the single JSON error shape every endpoint returns.
type ErrorResponse struct {
	Error   string `json:"error" example:"validation_error"`
	Message string `json:"message" example:"name is required"`
}

// respondError maps app errors to HTTP status codes in one place.
func respondError(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, apperr.ErrValidation):
		status, code = http.StatusBadRequest, "validation_error"
	case errors.Is(err, apperr.ErrUnauthorized):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, apperr.ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, apperr.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, apperr.ErrConflict):
		status, code = http.StatusConflict, "conflict"
	}
	msg := err.Error()
	if status == http.StatusInternalServerError {
		// Never leak internal details to the client; log them instead.
		slog.ErrorContext(c.Request.Context(), "internal error", "error", err,
			"route", c.FullPath(), "request_id", c.GetString("request_id"))
		msg = "something went wrong"
	}
	c.AbortWithStatusJSON(status, ErrorResponse{Error: code, Message: msg})
}

// bindJSON parses the body into dest and validates its `binding` tags.
func bindJSON(c *gin.Context, dest any) bool {
	if err := c.ShouldBindJSON(dest); err != nil {
		respondError(c, fmt.Errorf("%w: %v", apperr.ErrValidation, err))
		return false
	}
	return true
}

// idParam reads a positive integer path parameter like :id.
func idParam(c *gin.Context, name string) (uint, bool) {
	id, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || id == 0 {
		respondError(c, fmt.Errorf("%w: invalid %s", apperr.ErrValidation, name))
		return 0, false
	}
	return uint(id), true
}

func userID(c *gin.Context) uint { return c.GetUint(middleware.UserIDKey) }

// pageParams reads ?before=<cursor>&limit=<n>.
func pageParams(c *gin.Context) (before uint, limit int) {
	b, _ := strconv.ParseUint(c.Query("before"), 10, 64)
	limit, _ = strconv.Atoi(c.Query("limit"))
	return uint(b), limit
}

type dataResponse[T any] struct {
	Data T `json:"data"`
}

func respondData[T any](c *gin.Context, status int, data T) {
	c.JSON(status, dataResponse[T]{Data: data})
}

// Swagger can't describe generic types from other packages, so these plain
// structs document the paginated responses (same JSON as service.PageResult).
//
//nolint:unused // used only by Swagger annotations
type activityPage struct {
	Data       []models.Activity `json:"data"`
	NextCursor *uint             `json:"next_cursor"`
}

//nolint:unused // used only by Swagger annotations
type commentPage struct {
	Data       []models.Comment `json:"data"`
	NextCursor *uint            `json:"next_cursor"`
}
