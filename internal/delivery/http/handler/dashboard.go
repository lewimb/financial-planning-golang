package handler

import (
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type DashboardHandler struct {
	uc *usecase.DashboardUseCase
}

func NewDashboardHandler(uc *usecase.DashboardUseCase) *DashboardHandler {
	return &DashboardHandler{uc: uc}
}

func (h *DashboardHandler) Get(c *gin.Context) {
	userID := utils.ClaimId(c)
	data, err := h.uc.Get(userID)
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, data)
}
