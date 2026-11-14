package usecase

import (
	"errors"
	"log"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/utils"
	"golang.org/x/crypto/bcrypt"
)

var ErrUserExists = errors.New("this email is already in use")
var ErrInvalidCredentials = errors.New("invalid email or password")

type UserUseCase struct {
	repo domain.UserRepository
}

func NewUserUseCase(repo domain.UserRepository) *UserUseCase {
	return &UserUseCase{repo: repo}
}

func (uc *UserUseCase) GetAll() ([]domain.UserResponse, error) {
	users, err := uc.repo.GetAll()
	if err != nil {
		log.Printf("user: GetAll: %v", err)
	}
	return users, err
}

func (uc *UserUseCase) GetMe(userID int) (*domain.UserResponse, error) {
	user, err := uc.repo.GetByID(userID)
	if err != nil {
		log.Printf("user: GetMe userID=%d: %v", userID, err)
	}
	return user, err
}

func (uc *UserUseCase) Register(email, password, name string) (*domain.UserResponse, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 10)
	if err != nil {
		log.Printf("user: Register bcrypt error email=%s: %v", email, err)
		return nil, err
	}
	id, err := uc.repo.Create(email, string(hash), name)
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return nil, ErrUserExists
		}
		log.Printf("user: Register repo.Create email=%s: %v", email, err)
		return nil, err
	}
	return uc.repo.GetByID(id)
}

func (uc *UserUseCase) Login(email, password string) (*domain.User, string, error) {
	user, err := uc.repo.FindByEmail(email)
	if err != nil {
		log.Printf("user: Login FindByEmail email=%s: %v", email, err)
		return nil, "", ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		return nil, "", ErrInvalidCredentials
	}
	token, err := utils.GenerateJwt(user.ID, user.Name, user.Email)
	if err != nil {
		log.Printf("user: Login GenerateJwt email=%s: %v", email, err)
		return nil, "", err
	}
	return user, token, nil
}

func (uc *UserUseCase) UpdateProfile(userID int, req domain.UpdateProfileRequest) (*domain.UserProfileResponse, error) {
	profile, err := uc.repo.UpdateProfile(userID, req)
	if err != nil {
		log.Printf("user: UpdateProfile userID=%d: %v", userID, err)
	}
	return profile, err
}
