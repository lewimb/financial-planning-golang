package handler

import (
	"errors"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/usecase"
	"github.com/financial-planning/utils"
	"github.com/gin-gonic/gin"
)

type UserHandler struct {
	uc *usecase.UserUseCase
}

func NewUserHandler(uc *usecase.UserUseCase) *UserHandler {
	return &UserHandler{uc: uc}
}

func (h *UserHandler) Register(c *gin.Context) {
	var req struct {
		Email    string `json:"email" binding:"required,email"`
		Password string `json:"password" binding:"required"`
		Name     string `json:"name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "Invalid input: "+err.Error())
		return
	}
	user, err := h.uc.Register(req.Email, req.Password, req.Name)
	if err != nil {
		if errors.Is(err, usecase.ErrUserExists) {
			fail(c, 409, "User already exists")
			return
		}
		internalError(c, err)
		return
	}
	created(c, user, "User created successfully")
}

func (h *UserHandler) Login(c *gin.Context) {
	var req struct {
		Email    string `json:"email" binding:"required,email"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "Invalid input: "+err.Error())
		return
	}

	user, token, err := h.uc.Login(req.Email, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, usecase.ErrInvalidCredentials):
			fail(c, 401, err.Error())
		case errors.Is(err, usecase.ErrTooManyAttempts):
			failWithReason(c, 429, err.Error(), "rate_limited")
		default:
			internalError(c, err)
		}
		return
	}
	ok(c, gin.H{
		"access_token": token,
		"user": gin.H{
			"id":    user.ID,
			"email": user.Email,
			"name":  user.Name,
		},
	})
}

func (h *UserHandler) GetMe(c *gin.Context) {
	userID := utils.ClaimId(c)
	user, err := h.uc.GetMe(userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			fail(c, 404, "user not found")
			return
		}
		internalError(c, err)
		return
	}
	ok(c, gin.H{
		"id":         user.ID,
		"email":      user.Email,
		"name":       user.Name,
		"first_name": user.FirstName,
		"last_name":  user.LastName,
		"phone":      user.Phone,
		"created_at": user.CreatedAt,
	})
}

func (h *UserHandler) UpdateProfile(c *gin.Context) {
	userID := utils.ClaimId(c)
	var req domain.UpdateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "invalid request body")
		return
	}
	profile, err := h.uc.UpdateProfile(userID, req)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			fail(c, 404, "user not found")
			return
		}
		internalError(c, err)
		return
	}
	done(c, profile, "Profile updated successfully")
}
