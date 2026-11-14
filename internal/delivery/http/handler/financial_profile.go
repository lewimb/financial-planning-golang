package handler

import (
	"errors"
	"net/http"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type FinancialProfileHandler struct {
	uc *usecase.FinancialProfileUseCase
}

func NewFinancialProfileHandler(uc *usecase.FinancialProfileUseCase) *FinancialProfileHandler {
	return &FinancialProfileHandler{uc: uc}
}

func (h *FinancialProfileHandler) Upsert(c *gin.Context) {
	userID := utils.ClaimId(c)

	var req domain.UpsertFinancialProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid request body")
		return
	}

	profile, err := h.uc.Upsert(userID, req)
	if err != nil {
		respondError(c, err)
		return
	}

	done(c, profile, "Profile saved")
}

func (h *FinancialProfileHandler) Get(c *gin.Context) {
	userID := utils.ClaimId(c)

	profile, err := h.uc.Get(userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			fail(c, http.StatusNotFound, "profile not found")
			return
		}
		internalError(c, err)
		return
	}

	ok(c, profile)
}
