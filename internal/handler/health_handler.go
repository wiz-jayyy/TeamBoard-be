package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type HealthHandler struct {
	db  *gorm.DB
	rdb *redis.Client
}

func NewHealthHandler(db *gorm.DB, rdb *redis.Client) *HealthHandler {
	return &HealthHandler{db: db, rdb: rdb}
}

// Live godoc
// @Summary  Liveness check: is the process running?
// @Tags     health
// @Success  200 {object} map[string]string
// @Router   /healthz [get]
func (h *HealthHandler) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Ready godoc
// @Summary  Readiness check: can we serve traffic (Postgres and Redis reachable)?
// @Tags     health
// @Success  200 {object} map[string]string
// @Failure  503 {object} map[string]string
// @Router   /readyz [get]
func (h *HealthHandler) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	status := gin.H{"status": "ok", "database": "up", "redis": "up"}
	code := http.StatusOK
	if sqlDB, err := h.db.DB(); err != nil || sqlDB.PingContext(ctx) != nil {
		status["database"], status["status"], code = "down", "unavailable", http.StatusServiceUnavailable
	}
	if h.rdb.Ping(ctx).Err() != nil {
		status["redis"], status["status"], code = "down", "unavailable", http.StatusServiceUnavailable
	}
	c.JSON(code, status)
}
