package handler

import (
	"errors"
	"strconv"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type BudgetPlanHandler struct {
	uc *usecase.BudgetPlanUseCase
}

func NewBudgetPlanHandler(uc *usecase.BudgetPlanUseCase) *BudgetPlanHandler {
	return &BudgetPlanHandler{uc: uc}
}

type createBudgetPlanRequest struct {
	Year  int `json:"year"`
	Month int `json:"month"`
}

type replaceItemsRequest struct {
	Items []domain.BudgetPlanItemInput `json:"items"`
}

func (h *BudgetPlanHandler) Get(c *gin.Context) {
	userID := utils.ClaimId(c)
	year, err := strconv.Atoi(c.Param("year"))
	if err != nil {
		fail(c, 400, "tahun tidak valid")
		return
	}
	month, err := strconv.Atoi(c.Param("month"))
	if err != nil || month < 1 || month > 12 {
		fail(c, 400, "bulan tidak valid")
		return
	}

	plan, err := h.uc.Get(userID, year, month)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			fail(c, 404, "rencana belum dibuat")
			return
		}
		internalError(c, err)
		return
	}
	ok(c, plan)
}

func (h *BudgetPlanHandler) Create(c *gin.Context) {
	userID := utils.ClaimId(c)
	var req createBudgetPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "permintaan tidak valid")
		return
	}
	if req.Month < 1 || req.Month > 12 || req.Year < 2000 {
		fail(c, 400, "bulan atau tahun tidak valid")
		return
	}

	plan, err := h.uc.Create(userID, req.Year, req.Month)
	if err != nil {
		switch {
		case errors.Is(err, usecase.ErrProfileIncomplete):
			fail(c, 400, "Lengkapi profil keuangan (pemasukan bulanan) terlebih dahulu.")
		case errors.Is(err, domain.ErrConflict):
			fail(c, 409, "rencana untuk bulan ini sudah ada")
		default:
			internalError(c, err)
		}
		return
	}
	created(c, plan, "Rencana berhasil dibuat")
}

func (h *BudgetPlanHandler) ReplaceItems(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "id rencana tidak valid")
		return
	}
	var req replaceItemsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "permintaan tidak valid")
		return
	}

	plan, err := h.uc.ReplaceItems(userID, id, req.Items)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			fail(c, 404, "rencana tidak ditemukan")
		case errors.Is(err, domain.ErrInvalidInput):
			// Validation errors carry a user-facing message.
			fail(c, 400, err.Error())
		default:
			internalError(c, err)
		}
		return
	}
	done(c, plan, "Alokasi berhasil disimpan")
}

func (h *BudgetPlanHandler) Activate(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "id rencana tidak valid")
		return
	}

	plan, err := h.uc.Activate(userID, id)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			fail(c, 404, "rencana tidak ditemukan")
		case errors.Is(err, usecase.ErrUnbalanced):
			fail(c, 400, "Masih ada dana yang belum dialokasikan.")
		case errors.Is(err, usecase.ErrOverAllocated):
			fail(c, 400, "Alokasi melebihi dana yang tersedia.")
		case errors.Is(err, domain.ErrInvalidInput):
			fail(c, 400, err.Error())
		case errors.Is(err, domain.ErrConflict):
			fail(c, 409, "Rencana baru saja diubah. Muat ulang lalu simpan kembali.")
		default:
			internalError(c, err)
		}
		return
	}
	done(c, plan, "Rencana berhasil disimpan")
}

func (h *BudgetPlanHandler) Suggest(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		fail(c, 400, "id rencana tidak valid")
		return
	}

	result, err := h.uc.Suggest(c.Request.Context(), userID, id)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			fail(c, 404, "rencana tidak ditemukan")
		case errors.Is(err, usecase.ErrMLUnavailable):
			failWithReason(c, 503, "Usulan AI sedang tidak tersedia. Alokasi manual tetap bisa dipakai.", "unavailable")
		default:
			internalError(c, err)
		}
		return
	}
	ok(c, result)
}
