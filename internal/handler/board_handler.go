package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/service"
)

type BoardHandler struct {
	svc  *service.BoardService
	feed *service.FeedService
}

func NewBoardHandler(svc *service.BoardService, feed *service.FeedService) *BoardHandler {
	return &BoardHandler{svc: svc, feed: feed}
}

type createBoardRequest struct {
	Name        string `json:"name" binding:"required,max=120" example:"Sprint 12"`
	Description string `json:"description" binding:"max=1000"`
}

type updateBoardRequest struct {
	Name        *string `json:"name" binding:"omitempty,max=120"`
	Description *string `json:"description" binding:"omitempty,max=1000"`
}

type moveListRequest struct {
	Index *int `json:"index" binding:"required,min=0" example:"0"`
}

type createCardRequest struct {
	Title string `json:"title" binding:"required,max=200" example:"Write the README"`
}

// updateCardRequest uses Optional so that "field missing" and "field: null"
// mean different things (leave unchanged vs. clear it).
type updateCardRequest struct {
	Version     int                         `json:"version" binding:"required,min=1" example:"1"`
	Title       *string                     `json:"title"`
	Description *string                     `json:"description"`
	DueDate     service.Optional[time.Time] `json:"due_date" swaggertype:"string" example:"2027-01-31T17:00:00Z"`
	AssigneeID  service.Optional[uint]      `json:"assignee_id" swaggertype:"integer" example:"2"`
}

type moveCardRequest struct {
	ListID uint `json:"list_id" binding:"required" example:"3"`
	Index  *int `json:"index" binding:"required,min=0" example:"0"`
}

// ---------- Boards ----------

// ListBoards godoc
// @Summary   List boards in a workspace
// @Tags      boards
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Success   200 {object} dataResponse[[]models.Board]
// @Router    /workspaces/{wsID}/boards [get]
func (h *BoardHandler) ListBoards(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	boards, err := h.svc.ListBoards(c.Request.Context(), userID(c), wsID)
	if err != nil {
		respondError(c, err)
		return
	}
	if boards == nil {
		boards = []models.Board{}
	}
	respondData(c, http.StatusOK, boards)
}

// CreateBoard godoc
// @Summary   Create a board (member). It starts with To do / In progress / Done lists.
// @Tags      boards
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Param     Idempotency-Key header string false "Makes retries safe"
// @Param     body body createBoardRequest true "Board"
// @Success   201 {object} models.Board
// @Router    /workspaces/{wsID}/boards [post]
func (h *BoardHandler) CreateBoard(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	var req createBoardRequest
	if !bindJSON(c, &req) {
		return
	}
	b, err := h.svc.CreateBoard(c.Request.Context(), userID(c), wsID, req.Name, req.Description)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, b)
}

// GetBoard godoc
// @Summary      Get a board with all its lists and cards
// @Description  Served from the Redis cache when possible (see the X-Cache response header).
// @Tags         boards
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "Board ID"
// @Success      200 {object} models.Board
// @Failure      404 {object} ErrorResponse
// @Router       /boards/{id} [get]
func (h *BoardHandler) GetBoard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	data, hit, err := h.svc.GetBoard(c.Request.Context(), userID(c), id)
	if err != nil {
		respondError(c, err)
		return
	}
	if hit {
		c.Header("X-Cache", "HIT")
	} else {
		c.Header("X-Cache", "MISS")
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
}

// UpdateBoard godoc
// @Summary   Rename a board or change its description (member)
// @Tags      boards
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "Board ID"
// @Param     body body updateBoardRequest true "Fields to change"
// @Success   200 {object} models.Board
// @Router    /boards/{id} [patch]
func (h *BoardHandler) UpdateBoard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req updateBoardRequest
	if !bindJSON(c, &req) {
		return
	}
	b, err := h.svc.UpdateBoard(c.Request.Context(), userID(c), id, req.Name, req.Description)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, b)
}

// DeleteBoard godoc
// @Summary   Delete a board (admin)
// @Tags      boards
// @Security  BearerAuth
// @Param     id path int true "Board ID"
// @Success   204
// @Router    /boards/{id} [delete]
func (h *BoardHandler) DeleteBoard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteBoard(c.Request.Context(), userID(c), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// BoardActivity godoc
// @Summary   Board activity feed (cursor pagination: pass next_cursor as ?before=)
// @Tags      activity
// @Produce   json
// @Security  BearerAuth
// @Param     id     path  int true  "Board ID"
// @Param     before query int false "Cursor"
// @Param     limit  query int false "Page size (max 100)"
// @Success   200 {object} activityPage
// @Router    /boards/{id}/activity [get]
func (h *BoardHandler) BoardActivity(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	before, limit := pageParams(c)
	page, err := h.feed.BoardActivity(c.Request.Context(), userID(c), id, before, limit)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

// ---------- Lists ----------

// CreateList godoc
// @Summary   Add a list at the end of a board (member)
// @Tags      lists
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "Board ID"
// @Param     body body nameRequest true "List"
// @Success   201 {object} models.List
// @Router    /boards/{id}/lists [post]
func (h *BoardHandler) CreateList(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req nameRequest
	if !bindJSON(c, &req) {
		return
	}
	l, err := h.svc.CreateList(c.Request.Context(), userID(c), id, req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, l)
}

// RenameList godoc
// @Summary   Rename a list (member)
// @Tags      lists
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "List ID"
// @Param     body body nameRequest true "New name"
// @Success   200 {object} models.List
// @Router    /lists/{id} [patch]
func (h *BoardHandler) RenameList(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req nameRequest
	if !bindJSON(c, &req) {
		return
	}
	l, err := h.svc.RenameList(c.Request.Context(), userID(c), id, req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, l)
}

// MoveList godoc
// @Summary   Move a list to a new position (0 = first) (member)
// @Tags      lists
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "List ID"
// @Param     body body moveListRequest true "Target index"
// @Success   200 {object} models.List
// @Router    /lists/{id}/move [post]
func (h *BoardHandler) MoveList(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req moveListRequest
	if !bindJSON(c, &req) {
		return
	}
	l, err := h.svc.MoveList(c.Request.Context(), userID(c), id, *req.Index)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, l)
}

// DeleteList godoc
// @Summary   Delete a list and its cards (member)
// @Tags      lists
// @Security  BearerAuth
// @Param     id path int true "List ID"
// @Success   204
// @Router    /lists/{id} [delete]
func (h *BoardHandler) DeleteList(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteList(c.Request.Context(), userID(c), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Cards ----------

// CreateCard godoc
// @Summary   Add a card at the bottom of a list (member)
// @Tags      cards
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "List ID"
// @Param     Idempotency-Key header string false "Makes retries safe"
// @Param     body body createCardRequest true "Card"
// @Success   201 {object} models.Card
// @Router    /lists/{id}/cards [post]
func (h *BoardHandler) CreateCard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req createCardRequest
	if !bindJSON(c, &req) {
		return
	}
	card, err := h.svc.CreateCard(c.Request.Context(), userID(c), id, req.Title)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, card)
}

// GetCard godoc
// @Summary   Get a card with its assignee and attachments
// @Tags      cards
// @Produce   json
// @Security  BearerAuth
// @Param     id path int true "Card ID"
// @Success   200 {object} models.Card
// @Router    /cards/{id} [get]
func (h *BoardHandler) GetCard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	card, err := h.svc.GetCard(c.Request.Context(), userID(c), id)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, card)
}

// UpdateCard godoc
// @Summary      Update a card (member)
// @Description  Send the card's current `version`. If someone else changed the card since you loaded it, you get 409 Conflict instead of silently overwriting their change.
// @Tags         cards
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id   path int true "Card ID"
// @Param        body body updateCardRequest true "Fields to change"
// @Success      200 {object} models.Card
// @Failure      409 {object} ErrorResponse
// @Router       /cards/{id} [patch]
func (h *BoardHandler) UpdateCard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req updateCardRequest
	if !bindJSON(c, &req) {
		return
	}
	card, err := h.svc.UpdateCard(c.Request.Context(), userID(c), id, service.CardUpdate{
		Version: req.Version, Title: req.Title, Description: req.Description,
		DueDate: req.DueDate, AssigneeID: req.AssigneeID,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, card)
}

// MoveCard godoc
// @Summary   Move a card to a list and position (0 = top) (member)
// @Tags      cards
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "Card ID"
// @Param     body body moveCardRequest true "Target list and index"
// @Success   200 {object} models.Card
// @Router    /cards/{id}/move [post]
func (h *BoardHandler) MoveCard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req moveCardRequest
	if !bindJSON(c, &req) {
		return
	}
	card, err := h.svc.MoveCard(c.Request.Context(), userID(c), id, req.ListID, *req.Index)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, card)
}

// DeleteCard godoc
// @Summary   Delete a card (member)
// @Tags      cards
// @Security  BearerAuth
// @Param     id path int true "Card ID"
// @Success   204
// @Router    /cards/{id} [delete]
func (h *BoardHandler) DeleteCard(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteCard(c.Request.Context(), userID(c), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
