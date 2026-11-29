package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/financial-planning/internal/domain"
	"google.golang.org/genai"
)

var ErrChatUnavailable = errors.New("AI service unavailable")
var ErrChatOverloaded = errors.New("AI service overloaded")

// --- Gemini Client ---

type GeminiClient struct {
	client *genai.Client
	model  string
}

func NewGeminiClient(ctx context.Context) (*GeminiClient, error) {
	client, err := genai.NewClient(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("create gemini client: %w", err)
	}
	return &GeminiClient{
		client: client,
		model:  "gemini-3-flash-preview",
	}, nil
}

func (g *GeminiClient) Call(ctx context.Context, prompt string) (string, error) {
	const maxRetries = 3
	backoff := time.Second

	for attempt := range maxRetries {
		result, err := g.client.Models.GenerateContent(
			ctx,
			g.model,
			genai.Text(prompt),
			nil,
		)
		if err != nil {
			if isRateLimitErr(err) {
				if attempt == maxRetries-1 {
					return "", fmt.Errorf("%w: rate limit exceeded", ErrChatUnavailable)
				}
				log.Printf("gemini: rate limited, retrying in %v (attempt %d/%d)", backoff, attempt+1, maxRetries)
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-time.After(backoff):
					backoff *= 2
					continue
				}
			}
			if isOverloadedErr(err) {
				return "", fmt.Errorf("%w: %v", ErrChatOverloaded, err)
			}
			return "", fmt.Errorf("%w: %v", ErrChatUnavailable, err)
		}

		text := result.Text()
		if text == "" {
			return "", ErrChatUnavailable
		}
		return text, nil
	}

	return "", fmt.Errorf("%w: max retries exceeded", ErrChatUnavailable)
}

// StreamCall calls Gemini with streaming and invokes onChunk for each text chunk received.
func (g *GeminiClient) StreamCall(ctx context.Context, prompt string, onChunk func(string)) error {
	for chunk, err := range g.client.Models.GenerateContentStream(ctx, g.model, genai.Text(prompt), nil) {
		if err != nil {
			if isRateLimitErr(err) {
				return fmt.Errorf("%w: rate limit exceeded", ErrChatUnavailable)
			}
			if isOverloadedErr(err) {
				return fmt.Errorf("%w: %v", ErrChatOverloaded, err)
			}
			return fmt.Errorf("%w: %v", ErrChatUnavailable, err)
		}
		if text := chunk.Text(); text != "" {
			onChunk(text)
		}
	}
	return nil
}

func isRateLimitErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "429") ||
		strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "quota")
}

// isOverloadedErr matches Gemini's transient "model is currently experiencing
// high demand" 503/UNAVAILABLE responses, distinct from rate limiting.
func isOverloadedErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "503") ||
		strings.Contains(msg, "unavailable") ||
		strings.Contains(msg, "overloaded") ||
		strings.Contains(msg, "high demand")
}

// --- ChatUseCase ---

// chatModel is the language model behind the chatbot: *GeminiClient in
// production, a fake in tests.
type chatModel interface {
	Call(ctx context.Context, prompt string) (string, error)
	StreamCall(ctx context.Context, prompt string, onChunk func(string)) error
}

type ChatUseCase struct {
	txRepo      domain.TransactionRepository
	budgetRepo  domain.BudgetRepository
	goalRepo    domain.GoalRepository
	logRepo     domain.AiLogRepository
	profileRepo domain.FinancialProfileRepository
	gemini      chatModel
	now         func() time.Time
}

func NewChatUseCase(
	txRepo domain.TransactionRepository,
	budgetRepo domain.BudgetRepository,
	goalRepo domain.GoalRepository,
	logRepo domain.AiLogRepository,
	profileRepo domain.FinancialProfileRepository,
	gemini *GeminiClient,
) *ChatUseCase {
	return &ChatUseCase{
		txRepo:      txRepo,
		budgetRepo:  budgetRepo,
		goalRepo:    goalRepo,
		logRepo:     logRepo,
		profileRepo: profileRepo,
		gemini:      gemini,
		now:         time.Now,
	}
}

func (uc *ChatUseCase) GetHistory(userID int) ([]domain.AiLog, error) {
	logs, err := uc.logRepo.GetByUserID(userID)
	if err != nil {
		log.Printf("chat: GetHistory userID=%d: %v", userID, err)
	}
	return logs, err
}

func (uc *ChatUseCase) ClearHistory(userID int) error {
	if err := uc.logRepo.DeleteByUserID(userID); err != nil {
		log.Printf("chat: ClearHistory userID=%d: %v", userID, err)
		return err
	}
	return nil
}

func (uc *ChatUseCase) Ask(ctx context.Context, userID int, message string) (string, error) {
	prompt := uc.buildPrompt(userID, message)

	reply, err := uc.gemini.Call(ctx, prompt)
	if err != nil {
		log.Printf("gemini: failed to get reply for user %d: %v", userID, err)
		return "", err
	}

	if saveErr := uc.logRepo.Save(userID, message, reply); saveErr != nil {
		log.Printf("ai_logs: failed to save chat log for user %d: %v", userID, saveErr)
	}

	return reply, nil
}

// AskStream builds the same prompt as Ask and passes each chunk to onChunk as
// it arrives. Once the stream completes it saves the exchange to ai_logs, as
// Ask does: the chat page rebuilds the conversation from /chat/history, so an
// unsaved reply would vanish on the next load. A stream that fails or yields
// no text is not saved, so history never shows a cut-off or blank answer.
func (uc *ChatUseCase) AskStream(ctx context.Context, userID int, message string, onChunk func(string)) error {
	prompt := uc.buildPrompt(userID, message)

	var reply strings.Builder
	err := uc.gemini.StreamCall(ctx, prompt, func(chunk string) {
		reply.WriteString(chunk)
		onChunk(chunk)
	})
	if err != nil {
		log.Printf("gemini: stream failed for user %d: %v", userID, err)
		return err
	}
	if reply.Len() == 0 {
		return nil
	}

	if saveErr := uc.logRepo.Save(userID, message, reply.String()); saveErr != nil {
		log.Printf("ai_logs: failed to save chat log for user %d: %v", userID, saveErr)
	}
	return nil
}

// maxPromptRows caps each list in the prompt, so a user with very many
// categories, budgets or goals cannot inflate every request.
const maxPromptRows = 15

// buildPrompt is the one prompt both Ask and AskStream send. It used to
// carry only totals and counts, so the model could not say where money went
// and mistook the profile's self-reported "Fixed Expenses" for the biggest
// spending category. It now lists this month's spending by category, each
// budget and each active goal.
//
// Every lookup is best-effort: a failure drops that section and is logged,
// rather than failing the chat.
func (uc *ChatUseCase) buildPrompt(userID int, message string) string {
	now := uc.now()
	month, year := int(now.Month()), now.Year()
	var b strings.Builder

	b.WriteString(`You are a helpful financial assistant. Answer the user's question using only their financial data below.
Respond in the same language the user writes in (Indonesian or English).
Be concise and actionable. Amounts are in Indonesian Rupiah.
If the data below does not contain what the question needs, say so instead of guessing.
`)

	if profile, err := uc.profileRepo.GetByUserID(userID); err == nil {
		profile.NetAvailable = profile.MonthlyIncome - profile.FixedExpenses - profile.Debt
		b.WriteString("\n" + BuildFinancialProfileContext(profile))
		b.WriteString("(The profile figures are what the user entered at setup. \"Fixed Expenses\" is a self-reported monthly total, not a spending category: use the recorded transactions below for what they actually spent.)\n")
	} else if !errors.Is(err, domain.ErrNotFound) {
		log.Printf("chat: profile userID=%d: %v", userID, err)
	}

	fmt.Fprintf(&b, "\nRecorded transactions, %s %d:\n", now.Month(), year)
	if income, err := uc.txRepo.GetMonthlyIncome(userID); err == nil {
		fmt.Fprintf(&b, "- Income this month: %s\n", formatRupiah(income))
	} else {
		log.Printf("chat: income userID=%d: %v", userID, err)
	}
	if expense, err := uc.txRepo.GetMonthlyExpenses(userID); err == nil {
		fmt.Fprintf(&b, "- Spending this month: %s\n", formatRupiah(expense))
	} else {
		log.Printf("chat: expense userID=%d: %v", userID, err)
	}
	if net, err := uc.txRepo.GetNetSavings(userID); err == nil {
		fmt.Fprintf(&b, "- Net savings, all time: %s\n", formatRupiah(net))
	} else {
		log.Printf("chat: net savings userID=%d: %v", userID, err)
	}

	if cats, err := uc.txRepo.GetCategoryBreakdownDetailed(userID, month, year); err != nil {
		log.Printf("chat: category breakdown userID=%d: %v", userID, err)
	} else if len(cats) == 0 {
		b.WriteString("\nSpending by category this month: none recorded.\n")
	} else {
		b.WriteString("\nSpending by category this month (largest first):\n")
		for i, c := range cats {
			if i == maxPromptRows {
				fmt.Fprintf(&b, "- ...and %d more categories\n", len(cats)-maxPromptRows)
				break
			}
			fmt.Fprintf(&b, "- %s: %s (%.1f%%, %d transactions)\n", categoryName(c), formatRupiah(c.Total), c.Percentage, c.TransactionCount)
		}
	}

	if usage, err := uc.budgetRepo.GetUsage(userID, month, year); err != nil {
		log.Printf("chat: budgets userID=%d: %v", userID, err)
	} else if len(usage) == 0 {
		b.WriteString("\nBudgets: none set.\n")
	} else {
		b.WriteString("\nBudgets this month:\n")
		for i, u := range usage {
			if i == maxPromptRows {
				fmt.Fprintf(&b, "- ...and %d more budgets\n", len(usage)-maxPromptRows)
				break
			}
			fmt.Fprintf(&b, "- %s (%s): %s used of %s (%.0f%%), %s\n", u.Category, strings.ToLower(u.Period),
				formatRupiah(float64(u.Used)), formatRupiah(float64(u.Limit)), u.Percentage, u.Status)
		}
	}

	if goals, err := uc.goalRepo.GetAll(userID, true); err != nil {
		log.Printf("chat: goals userID=%d: %v", userID, err)
	} else if len(goals) == 0 {
		b.WriteString("\nActive goals: none.\n")
	} else {
		b.WriteString("\nActive goals:\n")
		for i, g := range goals {
			if i == maxPromptRows {
				fmt.Fprintf(&b, "- ...and %d more goals\n", len(goals)-maxPromptRows)
				break
			}
			pct := 0.0
			if g.TargetAmount > 0 {
				pct = float64(g.CurrentAmount) / float64(g.TargetAmount) * 100
			}
			fmt.Fprintf(&b, "- %s: %s of %s saved (%.0f%%), due %s, %s\n", g.Name,
				formatRupiah(float64(g.CurrentAmount)), formatRupiah(float64(g.TargetAmount)), pct,
				g.Deadline.Format("2 Jan 2006"), g.Status)
		}
	}

	b.WriteString("\nUser question: " + message)
	return b.String()
}

// categoryName shows the category as the user typed it, with the app's label
// when that differs (e.g. "food (Makanan)").
func categoryName(c domain.CategoryBreakdownItem) string {
	if c.Label == "" || strings.EqualFold(c.Label, c.Category) {
		return c.Category
	}
	return c.Category + " (" + c.Label + ")"
}
