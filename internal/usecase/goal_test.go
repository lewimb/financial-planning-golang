package usecase

import (
	"errors"
	"testing"

	"github.com/financial-planning/internal/domain"
)

type fakeGoalRepo struct {
	domain.GoalRepository // embedded: only the methods below are exercised
	addErr                error
	addCalls              int
	gotNet                float64
	gotAmount             int
	goal                  *domain.GoalResponse
}

func (f *fakeGoalRepo) AddContribution(id, userID, amount int, netSavings float64) error {
	f.addCalls++
	f.gotNet, f.gotAmount = netSavings, amount
	return f.addErr
}

func (f *fakeGoalRepo) GetByID(id, userID int) (*domain.GoalResponse, error) {
	if f.goal == nil {
		return nil, domain.ErrNotFound
	}
	return f.goal, nil
}

type fakeNetSavingsRepo struct {
	domain.TransactionRepository
	net float64
	err error
}

func (f *fakeNetSavingsRepo) GetNetSavings(userID int) (float64, error) { return f.net, f.err }

func TestAddContributionReturnsGoalAndPassesNetSavings(t *testing.T) {
	repo := &fakeGoalRepo{goal: &domain.GoalResponse{Id: 3, CurrentAmount: 700}}
	uc := NewGoalUseCase(repo, &fakeNetSavingsRepo{net: 5000})

	got, err := uc.AddContribution(3, 7, 200)
	if err != nil {
		t.Fatalf("AddContribution: %v", err)
	}
	if got.Id != 3 {
		t.Errorf("returned goal %d, want 3", got.Id)
	}
	if repo.gotNet != 5000 || repo.gotAmount != 200 {
		t.Errorf("repo got net=%v amount=%d, want 5000 and 200", repo.gotNet, repo.gotAmount)
	}
}

func TestAddContributionRejectsNonPositiveAmounts(t *testing.T) {
	for _, amount := range []int{0, -100} {
		repo := &fakeGoalRepo{}
		uc := NewGoalUseCase(repo, &fakeNetSavingsRepo{net: 5000})

		if _, err := uc.AddContribution(3, 7, amount); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("amount %d: want ErrInvalidInput, got %v", amount, err)
		}
		if repo.addCalls != 0 {
			t.Errorf("amount %d reached the repository", amount)
		}
	}
}

func TestAddContributionMapsErrors(t *testing.T) {
	dbDown := errors.New("connection refused")
	tests := []struct {
		name    string
		repoErr error
		netErr  error
		want    error
	}{
		{"over savings is a validation error", domain.ErrInsufficientSavings, nil, domain.ErrInvalidInput},
		{"missing goal stays not found", domain.ErrNotFound, nil, domain.ErrNotFound},
		{"repository failure passes through", dbDown, nil, dbDown},
		{"net savings failure passes through", nil, dbDown, dbDown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewGoalUseCase(&fakeGoalRepo{addErr: tt.repoErr}, &fakeNetSavingsRepo{net: 5000, err: tt.netErr})
			if _, err := uc.AddContribution(3, 7, 100); !errors.Is(err, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
		})
	}
}
