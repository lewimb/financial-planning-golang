package handler

import (
	"errors"
	"strconv"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type NotificationHandler struct {
	uc *usecase.NotificationUseCase
}

func NewNotificationHandler(uc *usecase.NotificationUseCase) *NotificationHandler {
	return &NotificationHandler{uc: uc}
}

func (h *NotificationHandler) GetAll(c *gin.Context) {
	userID := utils.ClaimId(c)
	unreadOnly := c.DefaultQuery("unread_only", "false") == "true"

	notifs, unreadCount, err := h.uc.GetNotifications(userID, unreadOnly)
	if err != nil {
		internalError(c, err)
		return
	}
	okWithMeta(c, notifs, gin.H{"unread_count": unreadCount})
}

func (h *NotificationHandler) MarkRead(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "invalid notification id")
		return
	}
	if err := h.uc.MarkRead(id, userID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			fail(c, 404, "notification not found")
			return
		}
		internalError(c, err)
		return
	}
	done(c, nil, "Notification marked as read")
}

func (h *NotificationHandler) MarkAllRead(c *gin.Context) {
	userID := utils.ClaimId(c)
	if err := h.uc.MarkAllRead(userID); err != nil {
		internalError(c, err)
		return
	}
	done(c, nil, "All notifications marked as read")
}

func (h *NotificationHandler) Delete(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "invalid notification id")
		return
	}
	if err := h.uc.Delete(id, userID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			fail(c, 404, "notification not found")
			return
		}
		internalError(c, err)
		return
	}
	done(c, nil, "Notification deleted")
}

func (h *NotificationHandler) GetPreferences(c *gin.Context) {
	userID := utils.ClaimId(c)
	prefs, err := h.uc.GetPreferences(userID)
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, prefs)
}

func (h *NotificationHandler) UpdatePreferences(c *gin.Context) {
	userID := utils.ClaimId(c)
	var prefs domain.NotificationPreferences
	if err := c.ShouldBindJSON(&prefs); err != nil {
		fail(c, 400, "invalid request body")
		return
	}
	saved, err := h.uc.UpdatePreferences(userID, prefs)
	if err != nil {
		internalError(c, err)
		return
	}
	done(c, saved, "Preferences updated")
}
