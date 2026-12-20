package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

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
	// Both default to the current period. A missing month used to become
	// month 0, which matches no transaction, so every MONTHLY budget showed
	// 0 spent and SAFE.
	now := time.Now()
	year, month := now.Year(), int(now.Month())
	if s := c.Query("year"); s != "" {
		y, err := strconv.Atoi(s)
		if err != nil {
			fail(c, 400, "invalid year")
			return
		}
		year = y
	}
	if s := c.Query("month"); s != "" {
		m, err := strconv.Atoi(s)
		if err != nil || m < 1 || m > 12 {
			fail(c, 400, "invalid month")
			return
		}
		month = m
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
		respondBudgetError(c, err)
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
		respondBudgetError(c, err)
		return
	}
	done(c, nil, "Budget deleted successfully")
}

// planManagedMessage is shown on the Budgets page when a write is refused.
const planManagedMessage = "This budget follows your budget plan. Change or remove it on the Budget Plan page."

// respondBudgetError adds the plan-ownership refusal to respondError.
func respondBudgetError(c *gin.Context, err error) {
	if errors.Is(err, usecase.ErrPlanManaged) {
		failWithReason(c, http.StatusConflict, planManagedMessage, "plan_managed")
		return
	}
	respondError(c, err)
}
