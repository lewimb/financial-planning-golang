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

// serverError hides the cause from the client. Use case errors at this point
// are database or network faults whose text (SQL, driver messages) is not
// for end users; the use case has already logged them.
func serverError(c *gin.Context) {
	c.JSON(500, gin.H{"error": "terjadi kesalahan pada server, coba lagi nanti"})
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
		c.JSON(400, gin.H{"error": "tahun tidak valid"})
		return
	}
	month, err := strconv.Atoi(c.Param("month"))
	if err != nil || month < 1 || month > 12 {
		c.JSON(400, gin.H{"error": "bulan tidak valid"})
		return
	}

	plan, err := h.uc.Get(userID, year, month)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			c.JSON(404, gin.H{"error": "rencana belum dibuat"})
			return
		}
		serverError(c)
		return
	}
	c.JSON(200, gin.H{"data": plan})
}

func (h *BudgetPlanHandler) Create(c *gin.Context) {
	userID := utils.ClaimId(c)
	var req createBudgetPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "permintaan tidak valid"})
		return
	}
	if req.Month < 1 || req.Month > 12 || req.Year < 2000 {
		c.JSON(400, gin.H{"error": "bulan atau tahun tidak valid"})
		return
	}

	plan, err := h.uc.Create(userID, req.Year, req.Month)
	if err != nil {
		switch {
		case errors.Is(err, usecase.ErrProfileIncomplete):
			c.JSON(400, gin.H{"error": "Lengkapi profil keuangan (pemasukan bulanan) terlebih dahulu."})
		case errors.Is(err, domain.ErrConflict):
			c.JSON(409, gin.H{"error": "rencana untuk bulan ini sudah ada"})
		default:
			serverError(c)
		}
		return
	}
	c.JSON(201, gin.H{"data": plan})
}

func (h *BudgetPlanHandler) ReplaceItems(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(400, gin.H{"error": "id rencana tidak valid"})
		return
	}
	var req replaceItemsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "permintaan tidak valid"})
		return
	}

	plan, err := h.uc.ReplaceItems(userID, id, req.Items)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			c.JSON(404, gin.H{"error": "rencana tidak ditemukan"})
		case errors.Is(err, domain.ErrInvalidInput):
			// Validation errors carry a user-facing message.
			c.JSON(400, gin.H{"error": err.Error()})
		default:
			serverError(c)
		}
		return
	}
	c.JSON(200, gin.H{"data": plan})
}

func (h *BudgetPlanHandler) Activate(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(400, gin.H{"error": "id rencana tidak valid"})
		return
	}

	if err := h.uc.Activate(userID, id); err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			c.JSON(404, gin.H{"error": "rencana tidak ditemukan"})
		case errors.Is(err, usecase.ErrUnbalanced):
			c.JSON(400, gin.H{"error": "Masih ada dana yang belum dialokasikan."})
		case errors.Is(err, usecase.ErrOverAllocated):
			c.JSON(400, gin.H{"error": "Alokasi melebihi dana yang tersedia."})
		case errors.Is(err, domain.ErrInvalidInput):
			c.JSON(400, gin.H{"error": err.Error()})
		case errors.Is(err, domain.ErrConflict):
			c.JSON(409, gin.H{"error": "Rencana baru saja diubah. Muat ulang lalu simpan kembali."})
		default:
			serverError(c)
		}
		return
	}
	c.JSON(200, gin.H{"message": "rencana berhasil disimpan"})
}

func (h *BudgetPlanHandler) Suggest(c *gin.Context) {
	userID := utils.ClaimId(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(400, gin.H{"error": "id rencana tidak valid"})
		return
	}

	result, err := h.uc.Suggest(c.Request.Context(), userID, id)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			c.JSON(404, gin.H{"error": "rencana tidak ditemukan"})
		case errors.Is(err, usecase.ErrMLUnavailable):
			c.JSON(503, gin.H{"error": "Usulan AI sedang tidak tersedia. Alokasi manual tetap bisa dipakai."})
		default:
			serverError(c)
		}
		return
	}
	c.JSON(200, gin.H{"data": result})
}
