package usecase

import (
	"errors"
	"log"
	"strings"
	"time"

	"github.com/financial-planning/internal/domain"
	"github.com/financial-planning/internal/ratelimit"
	"github.com/financial-planning/utils"
	"golang.org/x/crypto/bcrypt"
)

var ErrUserExists = errors.New("this email is already in use")
var ErrInvalidCredentials = errors.New("invalid email or password")

// ErrTooManyAttempts means the account had too many failed logins recently.
var ErrTooManyAttempts = errors.New("too many failed login attempts, try again later")

// Failed logins allowed per email before further attempts are refused until
// the window ends. Counted per account, not per IP, so guessing one user's
// password from many IPs is throttled too. The cost: someone who knows an
// email can lock its owner out for one window; the per-IP limit on the
// route keeps that from being done cheaply.
const (
	maxFailedLogins    = 5
	failedLoginsWindow = 15 * time.Minute
)

// Password length bounds. bcrypt only reads the first 72 bytes and
// golang.org/x/crypto refuses longer input outright, which used to surface
// as a 500.
const (
	minPasswordLen = 8
	maxPasswordLen = 72
)

// normalizeEmail is how every email is stored and looked up, so login is
// case-insensitive and one address cannot register twice in two casings.
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

type UserUseCase struct {
	repo         domain.UserRepository
	failedLogins *ratelimit.Window
}

func NewUserUseCase(repo domain.UserRepository) *UserUseCase {
	return &UserUseCase{repo: repo, failedLogins: ratelimit.New(maxFailedLogins, failedLoginsWindow)}
}

func (uc *UserUseCase) GetMe(userID int) (*domain.UserResponse, error) {
	user, err := uc.repo.GetByID(userID)
	if err != nil {
		log.Printf("user: GetMe userID=%d: %v", userID, err)
	}
	return user, err
}

func (uc *UserUseCase) Register(email, password, name string) (*domain.UserResponse, error) {
	if len(password) < minPasswordLen {
		return nil, invalidInput("password must be at least %d characters", minPasswordLen)
	}
	if len(password) > maxPasswordLen {
		return nil, invalidInput("password must be at most %d bytes", maxPasswordLen)
	}
	email = normalizeEmail(email)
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

// Login checks the throttle before the password, so a locked account cannot
// be probed at all. Unknown emails count as failures too, which keeps the
// throttle from revealing which emails are registered.
func (uc *UserUseCase) Login(email, password string) (*domain.User, string, error) {
	email = normalizeEmail(email)
	key := email
	if blocked, _ := uc.failedLogins.Blocked(key); blocked {
		return nil, "", ErrTooManyAttempts
	}

	user, err := uc.repo.FindByEmail(email)
	if err != nil {
		log.Printf("user: Login FindByEmail email=%s: %v", email, err)
		uc.failedLogins.Hit(key)
		return nil, "", ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		uc.failedLogins.Hit(key)
		return nil, "", ErrInvalidCredentials
	}
	uc.failedLogins.Reset(key)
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
