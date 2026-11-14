package usecase

import (
	"errors"
	"testing"

	"github.com/financial-planning/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

type fakeUserRepo struct {
	domain.UserRepository // embedded: only FindByEmail is exercised
	users                 map[string]*domain.User
}

func (f *fakeUserRepo) FindByEmail(email string) (*domain.User, error) {
	if u, ok := f.users[email]; ok {
		return u, nil
	}
	return nil, domain.ErrNotFound
}

func newLoginUC(t *testing.T) *UserUseCase {
	t.Helper()
	t.Setenv("SECRET_KEY", "test-secret")
	hash, err := bcrypt.GenerateFromPassword([]byte("right-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return NewUserUseCase(&fakeUserRepo{users: map[string]*domain.User{
		"ana@test.local": {ID: 1, Email: "ana@test.local", Name: "Ana", Password: string(hash)},
	}})
}

func TestLoginLocksAnEmailAfterRepeatedFailures(t *testing.T) {
	uc := newLoginUC(t)

	for i := 1; i <= maxFailedLogins; i++ {
		if _, _, err := uc.Login("ana@test.local", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("failure %d: want ErrInvalidCredentials, got %v", i, err)
		}
	}
	// Even the right password is refused while locked, so a locked account
	// cannot be probed. Case and spacing do not escape the lock.
	if _, _, err := uc.Login(" ANA@test.local ", "right-password"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after %d failures: want ErrTooManyAttempts, got %v", maxFailedLogins, err)
	}
}

func TestLoginSuccessResetsFailures(t *testing.T) {
	uc := newLoginUC(t)

	for i := 0; i < maxFailedLogins-1; i++ {
		uc.Login("ana@test.local", "wrong")
	}
	if _, token, err := uc.Login("ana@test.local", "right-password"); err != nil || token == "" {
		t.Fatalf("login with right password: token=%q err=%v", token, err)
	}
	// The count started over, so another full run of failures is allowed.
	for i := 1; i <= maxFailedLogins; i++ {
		if _, _, err := uc.Login("ana@test.local", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("failure %d after reset: got %v", i, err)
		}
	}
}

func TestLoginCountsUnknownEmails(t *testing.T) {
	uc := newLoginUC(t)

	// Unknown emails are throttled like known ones, so the lock does not
	// reveal which emails are registered.
	for i := 0; i < maxFailedLogins; i++ {
		uc.Login("nobody@test.local", "x")
	}
	if _, _, err := uc.Login("nobody@test.local", "x"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("want ErrTooManyAttempts, got %v", err)
	}
	// Other emails are unaffected.
	if _, _, err := uc.Login("ana@test.local", "right-password"); err != nil {
		t.Fatalf("other email: %v", err)
	}
}
