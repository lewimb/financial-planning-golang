package handler

import (
	"strconv"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type GoalHandler struct {
	uc *usecase.GoalUseCase
}

func NewGoalHandler(uc *usecase.GoalUseCase) *GoalHandler {
	return &GoalHandler{uc: uc}
}

func (h *GoalHandler) GetAll(c *gin.Context) {
	userID := utils.ClaimId(c)
	active := c.DefaultQuery("active", "false")
	goals, err := h.uc.GetGoals(userID, active == "true")
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, goals)
}

func (h *GoalHandler) GetByID(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "Invalid goal ID")
		return
	}
	goal, err := h.uc.GetByID(id, userID)
	if err != nil {
		respondError(c, err)
		return
	}
	ok(c, goal)
}

func (h *GoalHandler) GetOverview(c *gin.Context) {
	userID := utils.ClaimId(c)
	overview, err := h.uc.GetOverview(userID)
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, overview)
}

// GetMilestones returns the upcoming goals that GetOverview already loads.
func (h *GoalHandler) GetMilestones(c *gin.Context) {
	userID := utils.ClaimId(c)
	overview, err := h.uc.GetOverview(userID)
	if err != nil {
		internalError(c, err)
		return
	}
	ok(c, overview.Goals)
}

func (h *GoalHandler) Create(c *gin.Context) {
	userID := utils.ClaimId(c)
	var req domain.CreateGoalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "Invalid input: "+err.Error())
		return
	}
	goal, err := h.uc.Create(userID, req)
	if err != nil {
		respondError(c, err)
		return
	}
	created(c, goal, "Goal created successfully")
}

func (h *GoalHandler) Update(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "Invalid goal ID")
		return
	}
	var req domain.CreateGoalRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "Invalid input: "+err.Error())
		return
	}
	goal, err := h.uc.Update(id, userID, req)
	if err != nil {
		respondError(c, err)
		return
	}
	done(c, goal, "Goal updated successfully")
}

func (h *GoalHandler) Delete(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "Invalid goal ID")
		return
	}
	if err := h.uc.Delete(id, userID); err != nil {
		respondError(c, err)
		return
	}
	done(c, nil, "Goal deleted successfully")
}

// Contribute sets a goal's current_amount. Deprecated in favour of
// AddContribution: two clients sending totals overwrite each other.
func (h *GoalHandler) Contribute(c *gin.Context) {
	userID := utils.ClaimId(c)
	var req domain.GoalContributionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "Invalid input: "+err.Error())
		return
	}
	if req.GoalId <= 0 {
		fail(c, 400, "Invalid goal ID")
		return
	}
	goal, err := h.uc.Contribute(req.GoalId, userID, req.Contribution)
	if err != nil {
		respondError(c, err)
		return
	}
	done(c, goal, "Contribution successful")
}

// AddContribution adds the amount to the goal. 200, not 201: the response is
// the updated goal, not a new resource.
func (h *GoalHandler) AddContribution(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "Invalid goal ID")
		return
	}
	var req domain.AddContributionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "Invalid input: "+err.Error())
		return
	}
	goal, err := h.uc.AddContribution(id, userID, req.Amount)
	if err != nil {
		respondError(c, err)
		return
	}
	done(c, goal, "Contribution added")
}
