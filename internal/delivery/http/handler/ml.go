package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type MLHandler struct {
	uc *usecase.MLUseCase
}

func NewMLHandler(uc *usecase.MLUseCase) *MLHandler {
	return &MLHandler{uc: uc}
}

// respondMLError maps an ML failure: 503 when the ML service is down, so the
// client can show a "try later" state; anything else is a server fault.
func respondMLError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, usecase.ErrMLUnavailable):
		failWithReason(c, http.StatusServiceUnavailable, "ML service unavailable", "unavailable")
	case errors.Is(err, domain.ErrNotFound):
		fail(c, http.StatusNotFound, "forecast job not found")
	case errors.Is(err, domain.ErrInvalidInput):
		fail(c, http.StatusBadRequest, err.Error())
	default:
		internalError(c, err)
	}
}

func (h *MLHandler) GetAnalysis(c *gin.Context) {
	userID := utils.ClaimId(c)
	year := c.Query("year")
	month := c.Query("month")

	result, err := h.uc.GetAnalysis(userID, year, month)
	if err != nil {
		respondMLError(c, err)
		return
	}

	ok(c, result)
}

func (h *MLHandler) GetAnomaly(c *gin.Context) {
	userID := utils.ClaimId(c)
	year := c.Query("year")
	month := c.Query("month")

	result, err := h.uc.GetAnomaly(userID, year, month)
	if err != nil {
		respondMLError(c, err)
		return
	}

	ok(c, result)
}

func (h *MLHandler) GetForecast(c *gin.Context) {
	userID := utils.ClaimId(c)
	year := c.Query("year")
	month := c.Query("month")

	periods := 30
	if raw := c.Query("periods"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			periods = n
		}
	}

	result, err := h.uc.GetForecast(userID, periods, year, month)
	if err != nil {
		respondMLError(c, err)
		return
	}

	ok(c, result)
}

func (h *MLHandler) GetInsights(c *gin.Context) {
	userID := utils.ClaimId(c)
	year := c.Query("year")
	month := c.Query("month")

	result, err := h.uc.GetInsights(userID, year, month)
	if err != nil {
		respondMLError(c, err)
		return
	}

	ok(c, result)
}

func (h *MLHandler) StartForecast(c *gin.Context) {
	userID := utils.ClaimId(c)
	year := c.Query("year")
	month := c.Query("month")

	periods := 30
	if raw := c.Query("periods"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			periods = n
		}
	}

	result, err := h.uc.StartForecast(userID, periods, year, month)
	if err != nil {
		respondMLError(c, err)
		return
	}
	accepted(c, result)
}

func (h *MLHandler) GetForecastStatus(c *gin.Context) {
	userID := utils.ClaimId(c)
	jobID := c.Param("job_id")

	result, err := h.uc.GetForecastStatus(userID, jobID)
	if err != nil {
		respondMLError(c, err)
		return
	}
	ok(c, result)
}
