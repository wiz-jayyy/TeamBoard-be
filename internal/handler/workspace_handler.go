package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
	"github.com/wiz-jayyy/TeamBoard-be/internal/service"
)

type WorkspaceHandler struct {
	svc  *service.WorkspaceService
	feed *service.FeedService
}

func NewWorkspaceHandler(svc *service.WorkspaceService, feed *service.FeedService) *WorkspaceHandler {
	return &WorkspaceHandler{svc: svc, feed: feed}
}

type nameRequest struct {
	Name string `json:"name" binding:"required,max=120" example:"Product team"`
}

type roleRequest struct {
	Role string `json:"role" binding:"required,oneof=admin member viewer" example:"member"`
}

type inviteRequest struct {
	Email string `json:"email" binding:"required,email" example:"grace@example.com"`
	Role  string `json:"role" binding:"required,oneof=admin member viewer" example:"member"`
}

type acceptResponse struct {
	WorkspaceID uint `json:"workspace_id"`
}

// List godoc
// @Summary   List my workspaces (with my role in each)
// @Tags      workspaces
// @Produce   json
// @Security  BearerAuth
// @Success   200 {object} dataResponse[[]repository.WorkspaceWithRole]
// @Router    /workspaces [get]
func (h *WorkspaceHandler) List(c *gin.Context) {
	ws, err := h.svc.List(c.Request.Context(), userID(c))
	if err != nil {
		respondError(c, err)
		return
	}
	if ws == nil {
		ws = []repository.WorkspaceWithRole{}
	}
	respondData(c, http.StatusOK, ws)
}

// Create godoc
// @Summary   Create a workspace (you become its owner)
// @Tags      workspaces
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     body body nameRequest true "Workspace"
// @Success   201 {object} repository.WorkspaceWithRole
// @Router    /workspaces [post]
func (h *WorkspaceHandler) Create(c *gin.Context) {
	var req nameRequest
	if !bindJSON(c, &req) {
		return
	}
	ws, err := h.svc.Create(c.Request.Context(), userID(c), req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, ws)
}

// Get godoc
// @Summary   Get a workspace
// @Tags      workspaces
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Success   200 {object} repository.WorkspaceWithRole
// @Failure   404 {object} ErrorResponse
// @Router    /workspaces/{wsID} [get]
func (h *WorkspaceHandler) Get(c *gin.Context) {
	id, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	ws, err := h.svc.Get(c.Request.Context(), userID(c), id)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, ws)
}

// Rename godoc
// @Summary   Rename a workspace (admin)
// @Tags      workspaces
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Param     body body nameRequest true "New name"
// @Success   200 {object} repository.WorkspaceWithRole
// @Router    /workspaces/{wsID} [patch]
func (h *WorkspaceHandler) Rename(c *gin.Context) {
	id, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	var req nameRequest
	if !bindJSON(c, &req) {
		return
	}
	ws, err := h.svc.Rename(c.Request.Context(), userID(c), id, req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, ws)
}

// Delete godoc
// @Summary   Delete a workspace (owner)
// @Tags      workspaces
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Success   204
// @Router    /workspaces/{wsID} [delete]
func (h *WorkspaceHandler) Delete(c *gin.Context) {
	id, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), userID(c), id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Members godoc
// @Summary   List workspace members
// @Tags      members
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Success   200 {object} dataResponse[[]models.WorkspaceMember]
// @Router    /workspaces/{wsID}/members [get]
func (h *WorkspaceHandler) Members(c *gin.Context) {
	id, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	m, err := h.svc.Members(c.Request.Context(), userID(c), id)
	if err != nil {
		respondError(c, err)
		return
	}
	respondData(c, http.StatusOK, m)
}

// ChangeRole godoc
// @Summary   Change a member's role (owner)
// @Tags      members
// @Accept    json
// @Security  BearerAuth
// @Param     wsID   path int true "Workspace ID"
// @Param     userID path int true "User ID"
// @Param     body   body roleRequest true "Role"
// @Success   204
// @Router    /workspaces/{wsID}/members/{userID} [patch]
func (h *WorkspaceHandler) ChangeRole(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	target, ok := idParam(c, "userID")
	if !ok {
		return
	}
	var req roleRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.ChangeRole(c.Request.Context(), userID(c), wsID, target, req.Role); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// RemoveMember godoc
// @Summary   Remove a member (admin), or leave the workspace (your own user ID)
// @Tags      members
// @Security  BearerAuth
// @Param     wsID   path int true "Workspace ID"
// @Param     userID path int true "User ID"
// @Success   204
// @Router    /workspaces/{wsID}/members/{userID} [delete]
func (h *WorkspaceHandler) RemoveMember(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	target, ok := idParam(c, "userID")
	if !ok {
		return
	}
	if err := h.svc.RemoveMember(c.Request.Context(), userID(c), wsID, target); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Invite godoc
// @Summary   Invite someone by email (admin)
// @Tags      invitations
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Param     body body inviteRequest true "Invitation"
// @Success   201 {object} models.Invitation
// @Failure   409 {object} ErrorResponse
// @Router    /workspaces/{wsID}/invitations [post]
func (h *WorkspaceHandler) Invite(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	var req inviteRequest
	if !bindJSON(c, &req) {
		return
	}
	inv, err := h.svc.Invite(c.Request.Context(), userID(c), wsID, req.Email, req.Role)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, inv)
}

// Invitations godoc
// @Summary   List pending invitations (admin)
// @Tags      invitations
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Success   200 {object} dataResponse[[]models.Invitation]
// @Router    /workspaces/{wsID}/invitations [get]
func (h *WorkspaceHandler) Invitations(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	invs, err := h.svc.Invitations(c.Request.Context(), userID(c), wsID)
	if err != nil {
		respondError(c, err)
		return
	}
	if invs == nil {
		invs = []models.Invitation{}
	}
	respondData(c, http.StatusOK, invs)
}

// RevokeInvitation godoc
// @Summary   Cancel a pending invitation (admin)
// @Tags      invitations
// @Security  BearerAuth
// @Param     wsID path int true "Workspace ID"
// @Param     id   path int true "Invitation ID"
// @Success   204
// @Router    /workspaces/{wsID}/invitations/{id} [delete]
func (h *WorkspaceHandler) RevokeInvitation(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	id, ok := idParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.RevokeInvitation(c.Request.Context(), userID(c), wsID, id); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// PreviewInvitation godoc
// @Summary  See what an invitation is for (public)
// @Tags     invitations
// @Produce  json
// @Param    token path string true "Invitation token"
// @Success  200 {object} service.InvitationPreview
// @Failure  404 {object} ErrorResponse
// @Router   /invitations/{token} [get]
func (h *WorkspaceHandler) PreviewInvitation(c *gin.Context) {
	p, err := h.svc.PreviewInvitation(c.Request.Context(), c.Param("token"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

// AcceptInvitation godoc
// @Summary   Accept an invitation (must be logged in as the invited email)
// @Tags      invitations
// @Produce   json
// @Security  BearerAuth
// @Param     token path string true "Invitation token"
// @Success   200 {object} acceptResponse
// @Failure   403 {object} ErrorResponse
// @Router    /invitations/{token}/accept [post]
func (h *WorkspaceHandler) AcceptInvitation(c *gin.Context) {
	wsID, err := h.svc.AcceptInvitation(c.Request.Context(), userID(c), c.Param("token"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, acceptResponse{WorkspaceID: wsID})
}

// Activity godoc
// @Summary   Workspace activity feed (cursor pagination: pass next_cursor as ?before=)
// @Tags      activity
// @Produce   json
// @Security  BearerAuth
// @Param     wsID   path  int true  "Workspace ID"
// @Param     before query int false "Cursor"
// @Param     limit  query int false "Page size (max 100)"
// @Success   200 {object} activityPage
// @Router    /workspaces/{wsID}/activity [get]
func (h *WorkspaceHandler) Activity(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	before, limit := pageParams(c)
	page, err := h.feed.WorkspaceActivity(c.Request.Context(), userID(c), wsID, before, limit)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

// Search godoc
// @Summary   Search cards in a workspace (full-text, prefix matching)
// @Tags      search
// @Produce   json
// @Security  BearerAuth
// @Param     wsID path  int    true "Workspace ID"
// @Param     q    query string true "Search text"
// @Success   200 {object} dataResponse[[]models.Card]
// @Router    /workspaces/{wsID}/search [get]
func (h *WorkspaceHandler) Search(c *gin.Context) {
	wsID, ok := idParam(c, "wsID")
	if !ok {
		return
	}
	cards, err := h.feed.Search(c.Request.Context(), userID(c), wsID, c.Query("q"))
	if err != nil {
		respondError(c, err)
		return
	}
	respondData(c, http.StatusOK, cards)
}
