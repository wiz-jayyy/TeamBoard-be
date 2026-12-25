package handler

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/wiz-jayyy/TeamBoard-be/internal/realtime"
	"github.com/wiz-jayyy/TeamBoard-be/internal/service"
)

// ---------- Comments ----------

type CommentHandler struct {
	svc *service.CommentService
}

func NewCommentHandler(svc *service.CommentService) *CommentHandler {
	return &CommentHandler{svc: svc}
}

type commentRequest struct {
	Body string `json:"body" binding:"required,max=5000" example:"Looks good to me!"`
}

// List godoc
// @Summary   List a card's comments, newest first (cursor pagination)
// @Tags      comments
// @Produce   json
// @Security  BearerAuth
// @Param     id     path  int true  "Card ID"
// @Param     before query int false "Cursor"
// @Param     limit  query int false "Page size (max 100)"
// @Success   200 {object} commentPage
// @Router    /cards/{id}/comments [get]
func (h *CommentHandler) List(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	before, limit := pageParams(c)
	page, err := h.svc.List(c.Request.Context(), userID(c), id, before, limit)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

// Create godoc
// @Summary   Comment on a card (member)
// @Tags      comments
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "Card ID"
// @Param     Idempotency-Key header string false "Makes retries safe"
// @Param     body body commentRequest true "Comment"
// @Success   201 {object} models.Comment
// @Router    /cards/{id}/comments [post]
func (h *CommentHandler) Create(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req commentRequest
	if !bindJSON(c, &req) {
		return
	}
	cm, err := h.svc.Create(c.Request.Context(), userID(c), id, req.Body)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, cm)
}

// Update godoc
// @Summary   Edit your own comment
// @Tags      comments
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "Comment ID"
// @Param     body body commentRequest true "Comment"
// @Success   200 {object} models.Comment
// @Router    /comments/{id} [patch]
func (h *CommentHandler) Update(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req commentRequest
	if !bindJSON(c, &req) {
		return
	}
	cm, err := h.svc.Update(c.Request.Context(), userID(c), id, req.Body)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, cm)
}

// Delete godoc
// @Summary   Delete your own comment (admins can delete any)
// @Tags      comments
// @Security  BearerAuth
// @Param     id path int true "Comment ID"
// @Success   204
// @Router    /comments/{id} [delete]
func (h *CommentHandler) Delete(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), userID(c), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Attachments ----------

type AttachmentHandler struct {
	svc *service.AttachmentService
}

func NewAttachmentHandler(svc *service.AttachmentService) *AttachmentHandler {
	return &AttachmentHandler{svc: svc}
}

type presignRequest struct {
	FileName    string `json:"file_name" binding:"required,max=255" example:"design.png"`
	ContentType string `json:"content_type" binding:"required,max=255" example:"image/png"`
	Size        int64  `json:"size" binding:"required,min=1" example:"204800"`
}

type confirmRequest struct {
	ObjectKey   string `json:"object_key" binding:"required,max=500"`
	FileName    string `json:"file_name" binding:"required,max=255"`
	ContentType string `json:"content_type" binding:"required,max=255"`
}

type urlResponse struct {
	URL string `json:"url"`
}

// Presign godoc
// @Summary      Step 1 of an upload: get a presigned URL (member)
// @Description  PUT the file to upload_url with the returned headers, then call the confirm endpoint.
// @Tags         attachments
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id   path int true "Card ID"
// @Param        body body presignRequest true "File info"
// @Success      200 {object} service.UploadTicket
// @Router       /cards/{id}/attachments/presign [post]
func (h *AttachmentHandler) Presign(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req presignRequest
	if !bindJSON(c, &req) {
		return
	}
	t, err := h.svc.Presign(c.Request.Context(), userID(c), id, req.FileName, req.ContentType, req.Size)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

// Confirm godoc
// @Summary   Step 2 of an upload: record the uploaded file (member)
// @Tags      attachments
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     id   path int true "Card ID"
// @Param     body body confirmRequest true "Uploaded file"
// @Success   201 {object} models.Attachment
// @Router    /cards/{id}/attachments [post]
func (h *AttachmentHandler) Confirm(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	var req confirmRequest
	if !bindJSON(c, &req) {
		return
	}
	a, err := h.svc.Confirm(c.Request.Context(), userID(c), id, req.ObjectKey, req.FileName, req.ContentType)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, a)
}

// DownloadURL godoc
// @Summary   Get a short-lived download URL for an attachment
// @Tags      attachments
// @Produce   json
// @Security  BearerAuth
// @Param     id path int true "Attachment ID"
// @Success   200 {object} urlResponse
// @Router    /attachments/{id}/url [get]
func (h *AttachmentHandler) DownloadURL(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	url, err := h.svc.DownloadURL(c.Request.Context(), userID(c), id)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, urlResponse{URL: url})
}

// Delete godoc
// @Summary   Delete your own attachment (admins can delete any)
// @Tags      attachments
// @Security  BearerAuth
// @Param     id path int true "Attachment ID"
// @Success   204
// @Router    /attachments/{id} [delete]
func (h *AttachmentHandler) Delete(c *gin.Context) {
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), userID(c), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- Realtime ----------

type RealtimeHandler struct {
	broker   *realtime.Broker
	access   *service.Access
	upgrader websocket.Upgrader
}

func NewRealtimeHandler(b *realtime.Broker, access *service.Access, allowedOrigins []string) *RealtimeHandler {
	return &RealtimeHandler{
		broker: b,
		access: access,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 4096,
			// Only accept connections from our own frontend (blocks
			// cross-site WebSocket hijacking).
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				return origin == "" || slices.Contains(allowedOrigins, origin)
			},
		},
	}
}

// Connect godoc
// @Summary      Live updates for a board over WebSocket
// @Description  Connect with ws://host/v1/boards/{id}/ws?token=<access token>. Receives JSON events like {"type":"card.moved","board_id":1,"actor_id":2,"data":{...}} and {"type":"presence","data":{"users":[...]}}.
// @Tags         realtime
// @Param        id    path  int    true "Board ID"
// @Param        token query string true "Access token"
// @Success      101
// @Router       /boards/{id}/ws [get]
func (h *RealtimeHandler) Connect(c *gin.Context) {
	boardID, ok := idParam(c, "id")
	if !ok {
		return
	}
	uid := userID(c)
	if _, err := h.access.Board(c.Request.Context(), uid, boardID, service.RoleViewer); err != nil {
		respondError(c, err)
		return
	}
	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return // Upgrade already wrote an error response
	}
	h.broker.Serve(c.Request.Context(), conn, boardID, uid)
}
