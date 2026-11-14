package handler

import (
	"strconv"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type BudgetHandler struct {
	uc *usecase.BudgetUseCase
}

func NewBudgetHandler(uc *usecase.BudgetUseCase) *BudgetHandler {
	return &BudgetHandler{uc: uc}
}

func (h *BudgetHandler) GetAll(c *gin.Context) {
	userID := utils.ClaimId(c)
	budgets, err := h.uc.GetBudgets(userID, c.Query("category"), c.Query("month"), c.Query("year"))
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, budgets)
}

func (h *BudgetHandler) GetByID(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "invalid budget id")
		return
	}
	budget, err := h.uc.GetByID(userID, id)
	if err != nil {
		respondError(c, err)
		return
	}
	ok(c, budget)
}

func (h *BudgetHandler) Create(c *gin.Context) {
	userID := utils.ClaimId(c)
	var req domain.CreateBudgetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "invalid request")
		return
	}
	budget, err := h.uc.Create(userID, req)
	if err != nil {
		respondError(c, err)
		return
	}
	created(c, budget, "Budget created successfully")
}

func (h *BudgetHandler) GetUsage(c *gin.Context) {
	userID := utils.ClaimId(c)
	year, err := strconv.Atoi(c.Query("year"))
	if err != nil {
		fail(c, 400, "invalid year")
		return
	}
	monthStr := c.Query("month")
	var month int
	if monthStr != "" {
		month, err = strconv.Atoi(monthStr)
		if err != nil {
			fail(c, 400, "invalid month")
			return
		}
	}
	result, err := h.uc.GetUsage(userID, month, year)
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, result)
}

func (h *BudgetHandler) Update(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "invalid budget id")
		return
	}
	var req domain.UpdateBudgetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "invalid request")
		return
	}
	budget, err := h.uc.Update(userID, id, req.LimitAmount, req.AlertThreshold, req.Category)
	if err != nil {
		respondError(c, err)
		return
	}
	done(c, budget, "Budget updated successfully")
}

func (h *BudgetHandler) Delete(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "invalid budget id")
		return
	}
	if err := h.uc.Delete(userID, id); err != nil {
		respondError(c, err)
		return
	}
	done(c, nil, "Budget deleted successfully")
}
